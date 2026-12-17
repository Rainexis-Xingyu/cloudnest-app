import AVFoundation
import UniformTypeIdentifiers

// AVFoundation only sees a random local identifier. Requests for actual bytes
// go through the same authenticated transport as a version download.
@MainActor
final class VideoStream: NSObject, @preconcurrency AVAssetResourceLoaderDelegate {
    private let session: SessionState
    private let context: TransferContext
    private let fileID: Int64
    private let version: Int
    private let size: Int64
    private let type: UTType
    private var etag: String?
    private var jobs: [ObjectIdentifier: Task<Void, Never>] = [:]
    private var closed = false
    let asset: AVURLAsset
    var onFailure: ((String) -> Void)?

    static func format(_ file: any DownloadableFile) -> UTType? {
        guard !file.isDirectory, file.size > 0 else { return nil }
        switch (file.filename as NSString).pathExtension.lowercased() {
        case "mov": return .quickTimeMovie
        case "mp4": return .mpeg4Movie
        case "m4v": return UTType(filenameExtension: "m4v")
        default: return nil
        }
    }

    init(session: SessionState, file: any DownloadableFile, version: Int) throws {
        guard file.id > 0, version > 0, let type = Self.format(file),
              let url = URL(string: "cloudnest-video://asset/\(UUID().uuidString).\(type.preferredFilenameExtension ?? "mp4")")
        else { throw ServerError.invalidOperation }
        self.session = session
        self.context = try session.transferContext()
        self.type = type
        fileID = file.id
        size = file.size
        self.version = version
        asset = AVURLAsset(url: url, options: [
            AVURLAssetReferenceRestrictionsKey: AVAssetReferenceRestrictions.forbidAll.rawValue,
            AVURLAssetShouldSupportAliasDataReferencesKey: false
        ])
        super.init()
        asset.resourceLoader.setDelegate(self, queue: .main)
    }

    func close() {
        closed = true
        onFailure = nil
        asset.resourceLoader.setDelegate(nil, queue: nil)
        for job in jobs.values { job.cancel() }
        jobs.removeAll()
    }

    func resourceLoader(_ resourceLoader: AVAssetResourceLoader,
                        shouldWaitForLoadingOfRequestedResource request: AVAssetResourceLoadingRequest) -> Bool {
        guard !closed, request.request.url == asset.url, jobs.count < 4 else { return false }
        if let info = request.contentInformationRequest {
            info.contentType = type.identifier
            info.contentLength = size
            info.isByteRangeAccessSupported = true
        }
        guard let data = request.dataRequest else {
            request.finishLoading()
            return true
        }
        let key = ObjectIdentifier(request)
        jobs[key] = Task {
            defer { jobs[key] = nil }
            do {
                let range = try Self.range(start: data.requestedOffset, current: data.currentOffset,
                                           length: data.requestedLength, toEnd: data.requestsAllDataToEndOfResource,
                                           size: size)
                try await read(range) { data.respond(with: $0) }
                if !request.isCancelled { request.finishLoading() }
            } catch {
                guard !request.isCancelled else { return }
                request.finishLoading(with: error)
                if !closed && !Task.isCancelled {
                    onFailure?((error as? ServerError)?.localizedDescription ?? "视频读取中断，请检查网络或重新打开。")
                }
            }
        }
        return true
    }

    func resourceLoader(_ resourceLoader: AVAssetResourceLoader, didCancel request: AVAssetResourceLoadingRequest) {
        jobs.removeValue(forKey: ObjectIdentifier(request))?.cancel()
    }

    static func range(start: Int64, current: Int64, length: Int, toEnd: Bool, size: Int64) throws -> Range<Int64> {
        guard start >= 0, start <= current, current <= size, length >= 0 else { throw TransferError.invalidDownload }
        let end = toEnd ? size : start + min(Int64(length), size - start)
        guard current <= end else { throw TransferError.invalidDownload }
        return current..<end
    }

    private func checkSession() throws {
        try Task.checkCancellation()
        guard !closed, session.transferIdentity == context.identity,
              try session.transferContext().token == context.token else { throw ServerError.sessionChanged }
    }

    static func validate(_ response: HTTPURLResponse, range: Range<Int64>, size: Int64, etag: String?) throws -> DownloadIdentity {
        let identity = try DownloadIdentity(response: response)
        // A normal file download could restart on 200. A player may already
        // have decoded another range, so never accept that fallback here.
        guard !range.isEmpty, response.statusCode == 206,
              response.value(forHTTPHeaderField: "Content-Range") == "bytes \(range.lowerBound)-\(range.upperBound - 1)/\(size)",
              identity.length == range.count, etag == nil || etag == identity.etag
        else { throw TransferError.invalidDownload }
        return identity
    }

    func read(_ range: Range<Int64>, deliver: (Data) -> Void) async throws {
        try checkSession()
        guard range.lowerBound >= 0, range.upperBound <= size else { throw TransferError.invalidDownload }
        if range.isEmpty { return }
        do {
            let (stream, response) = try await context.api.downloadResponse(
                context.origin, token: context.token, fileID: fileID, archive: false, version: version,
                start: range.lowerBound, end: range.upperBound - 1, etag: etag)
            defer { stream.cancel() }
            try checkSession()
            let identity = try Self.validate(response, range: range, size: size, etag: etag)
            etag = identity.etag
            var remaining = identity.length
            for try await chunk in stream.chunks {
                defer { chunk.acknowledge() }
                try checkSession()
                guard chunk.data.count <= remaining else { throw TransferError.invalidDownload }
                remaining -= Int64(chunk.data.count)
                deliver(chunk.data)
            }
            try checkSession()
            guard remaining == 0 else { throw TransferError.invalidDownload }
        } catch {
            session.observeTransferFailure(error, context: context)
            throw error
        }
    }
}
