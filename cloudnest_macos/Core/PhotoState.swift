import Foundation
import Observation

private enum PhotoThumbnailResult: Sendable {
    case image(Int64,Data)
    case failure(Int64,String)
}

@MainActor @Observable
final class PhotoState {
    private let session: SessionState
    private let identity: TransferIdentity?
    private let loginID: UUID
    private var operation: Task<Void,Never>?
    private var generation = UUID()
    private var navigation = MediaPageNavigation()
    private(set) var page: PhotoPage?
    private(set) var busy = false
    private(set) var thumbnails: [Int64:Data] = [:]
    private(set) var thumbnailErrors: [Int64:String] = [:]
    private(set) var error: String?
    var canPrevious: Bool { page.map { navigation.canPrevious(from:$0.page) } ?? false }

    init(session: SessionState) { self.session = session; identity = session.transferIdentity; loginID = session.loginID }

    func load(_ query: PhotoQuery, page number: Int = 1, continuing: Bool = false) async {
        operation?.cancel()
        if number == 1 && !continuing { navigation = MediaPageNavigation() }
        let id = UUID(); generation = id
        busy = true; page = nil; thumbnails = [:]; thumbnailErrors = [:]; error = nil
        let task = Task {
            defer { if generation == id { busy = false; operation = nil } }
            do {
                try session.requireTransferIdentity(identity)
                guard session.loginID == loginID else { throw ServerError.sessionChanged }
                let cursor = try navigation.cursor(for:number)
                let result = try await session.photos(query:query,page:number,cursor:cursor,mode:navigation.mode)
                try Task.checkCancellation(); try session.requireTransferIdentity(identity)
                guard generation == id else { return }
                try navigation.accept(page:number,mode:result.mode,next:result.nextCursor)
                page = result; busy = false
                try await fetchThumbnails(result.items, generation: id)
            } catch is CancellationError { return }
            catch {
                guard generation == id else { return }
                page = nil; thumbnails = [:]; thumbnailErrors = [:]
                navigation = MediaPageNavigation()
                self.error = (error as? ServerError)?.localizedDescription ?? "照片读取失败，请检查连接后刷新。"
            }
        }
        operation = task; await task.value
    }

    var canRetryThumbnails: Bool { operation == nil && !thumbnailErrors.isEmpty }

    func retryFailedThumbnails() async {
        guard canRetryThumbnails, let page else { return }
        guard session.loginID == loginID, session.transferIdentity == identity else {
            discard()
            return
        }
        let missing = page.items.filter { thumbnailErrors[$0.id] != nil }
        let id = generation
        let task = Task {
            defer { if generation == id { operation = nil } }
            do {
                try await fetchThumbnails(missing, generation: id)
            } catch {
                if generation == id { discard() }
            }
        }
        operation = task
        await task.value
    }

    private func fetchThumbnails(_ items: [FileItem], generation id: UUID) async throws {
        try Task.checkCancellation()
        try session.requireTransferIdentity(identity)
        guard generation == id, session.loginID == loginID else { throw ServerError.sessionChanged }
        // At most four requests and fifty 512-KiB encoded thumbnails.
        // Page replacement cancels requests and drops the whole cache.
        let fetch: @MainActor @Sendable (FileItem) async -> PhotoThumbnailResult = { [session, loginID] file in
            do {
                try Task.checkCancellation()
                guard session.loginID == loginID else { throw ServerError.sessionChanged }
                return .image(file.id,try await session.photoThumbnail(fileID:file.id))
            }
            catch { return .failure(file.id,(error as? ServerError)?.localizedDescription ?? "缩略图未能加载，可刷新或预览原图。") }
        }
        try await withThrowingTaskGroup(of:PhotoThumbnailResult.self) { group in
            var next = 0
            while next < min(4,items.count) {
                let file = items[next]
                group.addTask { await fetch(file) }; next += 1
            }
            for try await value in group {
                try Task.checkCancellation(); try session.requireTransferIdentity(identity)
                guard generation == id, session.loginID == loginID else { throw ServerError.sessionChanged }
                switch value {
                case let .image(fileID,data):
                    thumbnails[fileID] = data
                    thumbnailErrors[fileID] = nil
                case let .failure(fileID,message): thumbnailErrors[fileID] = message
                }
                if next < items.count {
                    let file = items[next]
                    group.addTask { await fetch(file) }; next += 1
                }
            }
        }
    }

    func next() async {
        guard !busy,let page,page.hasNext else { return }
        await load(page.query,page:page.page+1,continuing:true)
    }
    func previous() async {
        guard !busy,let page,canPrevious else { return }
        await load(page.query,page:page.page-1,continuing:true)
    }
    func discard() {
        generation = UUID(); operation?.cancel(); operation = nil
        page = nil; thumbnails = [:]; thumbnailErrors = [:]; busy = false; error = nil
        navigation = MediaPageNavigation()
    }
}
