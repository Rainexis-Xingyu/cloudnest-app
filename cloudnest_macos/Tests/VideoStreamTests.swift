import Foundation
import CryptoKit
import Testing
@testable import CloudNestCore

@Test @MainActor func videoRangeClampsAtEOFAndRejectsInvalidOffsets() throws {
    #expect(try VideoStream.range(start: 10, current: 12, length: 8, toEnd: false, size: 24) == 12..<18)
    #expect(try VideoStream.range(start: 10, current: 12, length: 0, toEnd: true, size: 24) == 12..<24)
    #expect(try VideoStream.range(start: 20, current: 24, length: .max, toEnd: false, size: 24).isEmpty)
    #expect(try VideoStream.range(start: 20, current: 21, length: .max, toEnd: false, size: .max) == 21..<Int64.max)
    for (start, current, length) in [(-1, 0, 1), (8, 7, 4), (8, 13, 4), (16, 25, 10), (0, 0, -1)] {
        #expect(throws: TransferError.invalidDownload) {
            try VideoStream.range(start: Int64(start), current: Int64(current), length: length, toEnd: false, size: 24)
        }
    }
}

@Test @MainActor func videoRequiresExactPartialContentAndUnchangedRepresentation() throws {
    let body = Data("abcdefgh".utf8)
    let digest = SHA256.hash(data: body)
    let tag = "\"sha256-\(TransferDisk.hex(digest))\""
    func verify(status: Int = 206, range: String = "bytes 3-6/8", length: Int = 4, prior: String? = nil) throws -> String {
        let headers = ["ETag": tag, "Repr-Digest": "sha-256=:\(Data(digest).base64EncodedString()):",
                       "Content-Length": String(length), "Content-Range": range]
        let response = try #require(HTTPURLResponse(url: URL(string: "https://video.test")!, statusCode: status,
                                                   httpVersion: nil, headerFields: headers))
        return try VideoStream.validate(response, range: 3..<7, size: 8, etag: prior).etag
    }
    #expect(try verify() == tag)
    #expect(try verify(prior: tag) == tag)
    #expect(throws: TransferError.invalidDownload) { try verify(status: 200) }
    #expect(throws: TransferError.invalidDownload) { try verify(range: "bytes 3-6/9") }
    #expect(throws: TransferError.invalidDownload) { try verify(range: "bytes 2-5/8") }
    #expect(throws: TransferError.invalidDownload) { try verify(length: 3) }
    #expect(throws: TransferError.invalidDownload) { try verify(prior: "\"changed\"") }
}
