import CryptoKit
import Foundation
import Synchronization
import Testing
@testable import Unimich

@Suite("Large video preflight")
struct LargeContentPreflightTests {
    @Test func preparedBatchDoesNotRehashOnDuplicate() async throws {
        let fixture = LargePreflightFixture(busy: false, digest: "", proof: "")
        let host = "cached-\(UUID().uuidString.lowercased()).invalid"
        LargePreflightProtocol.fixtures.withLock { $0[host] = fixture }
        defer { LargePreflightProtocol.fixtures.withLock { $0.removeValue(forKey: host) } }
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [LargePreflightProtocol.self]
        let client = LibraryMutationClient(apiURL: URL(string: "https://\(host)/api")!, token: "synthetic", userID: UUID().uuidString, configuration: configuration)
        defer { client.cancel() }
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try Data("abc".utf8).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }
        let cached = try await LibraryMutationClient.checksumValues(file)
        #expect(cached.sha256 == "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
        async let first = client.uploadWithNetworkPolicy(file: file, filename: "one.jpg", created: .now, modified: .now, favorite: false, allowsCellularAccess: true, admission: .prepared(cached))
        async let second = client.uploadWithNetworkPolicy(file: file, filename: "two.jpg", created: .now, modified: .now, favorite: false, allowsCellularAccess: true, admission: .prepared(cached))
        let results = try await [first, second]
        #expect(results.allSatisfy { $0.status == "duplicate" && $0.checksum == cached.base64 })
        #expect(fixture.batchSizes.withLock { $0 } == [2])
    }

    @Test(arguments: [false, true])
    func largeVideoNeverUploadsBeforeDefinitiveProof(busy: Bool) async throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        FileManager.default.createFile(atPath: file.path, contents: nil)
        let output = try FileHandle(forWritingTo: file)
        try output.truncate(atOffset: 65 * 1024 * 1024)
        try output.close()
        defer { try? FileManager.default.removeItem(at: file) }
        var digest = SHA256()
        var mac = HMAC<SHA256>(key: SymmetricKey(data: Data(repeating: 7, count: 32)))
        let chunk = Data(repeating: 0, count: 1024 * 1024)
        for _ in 0 ..< 65 { digest.update(data: chunk); mac.update(data: chunk) }
        let fixture = LargePreflightFixture(busy: busy, digest: digest.finalize().map { String(format: "%02x", $0) }.joined(), proof: mac.finalize().map { String(format: "%02x", $0) }.joined())
        let host = "large-\(UUID().uuidString.lowercased()).invalid"
        LargePreflightProtocol.fixtures.withLock { $0[host] = fixture }
        defer { LargePreflightProtocol.fixtures.withLock { $0.removeValue(forKey: host) } }
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [LargePreflightProtocol.self]
        let client = LibraryMutationClient(apiURL: URL(string: "https://\(host)/api")!, token: "synthetic", userID: UUID().uuidString, configuration: configuration)
        defer { client.cancel() }
        do {
            if busy {
                _ = try await client.uploadWithNetworkPolicy(file: file, filename: "DJI-synthetic.mp4", created: .now, modified: .now, favorite: false, allowsCellularAccess: false)
                Issue.record("Busy proof unexpectedly succeeded")
            } else {
                async let first = client.uploadWithNetworkPolicy(file: file, filename: "DJI-synthetic.mp4", created: .now, modified: .now, favorite: false, allowsCellularAccess: false)
                async let second = client.uploadWithNetworkPolicy(file: file, filename: "DJI-synthetic.mp4", created: .now, modified: .now, favorite: false, allowsCellularAccess: false)
                let results = try await [first, second]
                #expect(results.allSatisfy { $0.id == fixture.assetID && $0.status == "created" })
            }
        } catch {
            #expect(busy)
        }
        let observed = fixture.state.withLock { $0 }
        #expect(observed.challenge && observed.verified)
        #expect(observed.originalUploads == 0)
        #expect(busy || observed.polls == 2)
        #expect(observed.peakProofs == 1)
    }
}

private final nonisolated class LargePreflightFixture: Sendable {
    struct State { var challenge = false; var verified = false; var originalUploads = 0; var polls = 0; var activeProofs = 0; var peakProofs = 0 }
    let state = Mutex(State())
    let batchSizes = Mutex<[Int]>([])
    let busy: Bool
    let digest: String
    let proof: String
    let assetID = UUID().uuidString.lowercased()
    let challengeID = UUID().uuidString.lowercased()
    init(busy: Bool, digest: String, proof: String) { self.busy = busy; self.digest = digest; self.proof = proof }

    func reply(_ request: URLRequest) throws -> (Int, Data) {
        let path = request.url!.path
        var body = request.httpBody ?? Data()
        if let stream = request.httpBodyStream {
            stream.open(); defer { stream.close() }
            var buffer = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable { let count = stream.read(&buffer, maxLength: buffer.count); if count <= 0 { break }; body.append(contentsOf: buffer.prefix(count)) }
        }
        if path == "/api/assets" { state.withLock { $0.originalUploads += 1 }; throw URLError(.badServerResponse) }
        let object = body.isEmpty ? [:] : (try JSONSerialization.jsonObject(with: body) as? [String: Any] ?? [:])
        var status = 200
        let response: [String: Any]
        if path.hasSuffix("bulk-upload-check") {
            let items = try #require(object["assets"] as? [[String: String]])
            batchSizes.withLock { $0.append(items.count) }
            if digest.isEmpty {
                let results = try items.reversed().map { ["id": try #require($0["id"]), "action": "reject", "assetId": assetID] }
                return try (200, JSONSerialization.data(withJSONObject: ["results": results]))
            }
            response = ["results": try items.map { ["id": try #require($0["id"]), "action": "accept"] }]
        } else if path.hasSuffix("capabilities") {
            response = ["enabled": true, "protocol": 1, "maxBytes": 67108864, "maxFileBytes": 9007199254740991, "proofProtocols": [1, 2]]
        } else if path.hasSuffix("challenges") {
            #expect(object["sha256"] as? String == digest)
            #expect(object["size"] as? Int == 65 * 1024 * 1024)
            #expect(object["protocol"] as? Int == 2)
            state.withLock { $0.challenge = true }
            status = 201
            response = ["id": challengeID, "nonce": Data(repeating: 7, count: 32).base64EncodedString(), "expiresIn": 86400, "algorithm": "hmac-sha256-file-v1"]
        } else if path.hasSuffix("/verify"), request.httpMethod == "POST" {
            #expect(object["proof"] as? String == proof)
            #expect(body.count < 1024)
            state.withLock { $0.verified = true; $0.activeProofs += 1; $0.peakProofs = max($0.peakProofs, $0.activeProofs) }
            status = busy ? 503 : 202
            response = busy ? ["message": "Retry verification"] : ["status": "processing"]
        } else if path.hasSuffix("/verify"), request.httpMethod == "GET" {
            state.withLock { $0.polls += 1; $0.activeProofs -= 1 }
            response = ["status": "created", "id": assetID]
        } else { throw URLError(.unsupportedURL) }
        return try (status, JSONSerialization.data(withJSONObject: response))
    }
}

private final nonisolated class LargePreflightProtocol: URLProtocol, @unchecked Sendable {
    static let fixtures = Mutex<[String: LargePreflightFixture]>([:])
    override class func canInit(with _: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        do {
            guard let url = request.url, let fixture = Self.fixtures.withLock({ $0[url.host ?? ""] }) else { throw URLError(.unsupportedURL) }
            let (status, data) = try fixture.reply(request)
            client?.urlProtocol(self, didReceive: HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch { client?.urlProtocol(self, didFailWithError: error) }
    }
    override func stopLoading() {}
}
