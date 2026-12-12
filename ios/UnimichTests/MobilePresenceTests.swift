import Foundation
import Testing
@testable import Unimich

struct MobilePresenceTests {
    @Test func socketUsesVerifiedAPIPathAndHeaderOnly() throws {
        let url = try #require(URL(string: "https://example.org/photos/api/?old=true"))
        let request = try #require(MobilePresence.request(endpoint: url, token: "fixture"))
        #expect(request.url?.absoluteString == "wss://example.org/photos/api/socket.io/?EIO=4&transport=websocket")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer fixture")
    }

    @Test func changesDoNotDependOnThumbnailCompletion() {
        let frame = #"42["MobileAssetChangedV1",{"id":"11111111-1111-4111-8111-111111111111","month":"2021-02"}]"#
        #expect(MobilePresence.change(frame)?.month == "2021-02")
        #expect(MobilePresence.change(frame.replacingOccurrences(of: #","month":"2021-02""#, with: ""))?.id != nil)
        #expect(MobilePresence.change("42[]") == nil)
    }

    @Test func onlyOwnerReadyEventTriggersSync() {
        let frame = #"42["on_upload_success",{"ownerId":"owner","id":"11111111-1111-4111-8111-111111111111","updatedAt":"2026-12-12T10:05:11.122Z"}]"#
        #expect(MobilePresence.upload(frame, owner: "owner") != nil)
        #expect(MobilePresence.upload(frame, owner: "other") == nil)
        #expect(MobilePresence.upload(frame.replacingOccurrences(of: "on_upload_success", with: "on_asset_update"), owner: "owner") == nil)
    }
}

#if targetEnvironment(simulator)
import Network

/// 模拟器回环服务只处理合成数据，验证 URLSession 的握手、定时器和 Socket.IO 文本帧。
@MainActor
private final class PresenceLoopback {
    var frames: [String] = []
    var connection: NWConnection?
    let listener: NWListener

    init() throws {
        let parameters = NWParameters.tcp
        parameters.requiredInterfaceType = .loopback
        let options = NWProtocolWebSocket.Options()
        options.autoReplyPing = true
        parameters.defaultProtocolStack.applicationProtocols.insert(options, at: 0)
        listener = try NWListener(using: parameters)
        listener.newConnectionHandler = { [weak self] connection in
            Task { @MainActor in
                guard let self else { return }
                self.connection = connection
                connection.start(queue: .main)
                self.send(#"0{"sid":"fixture","upgrades":[],"pingInterval":25000,"pingTimeout":20000}"#)
                self.read(connection)
            }
        }
        listener.start(queue: .main)
    }

    func send(_ text: String) {
        let metadata = NWProtocolWebSocket.Metadata(opcode: .text)
        let context = NWConnection.ContentContext(identifier: "frame", metadata: [metadata])
        connection?.send(content: Data(text.utf8), contentContext: context, isComplete: true, completion: .idempotent)
    }

    func read(_ connection: NWConnection) {
        connection.receiveMessage { [weak self] data, _, _, error in
            guard let data, error == nil else { return }
            Task { @MainActor in
                guard let self else { return }
                let text = String(decoding: data, as: UTF8.self)
                self.frames.append(text)
                if text == "40" { self.send(#"40{"sid":"fixture"}"#); self.send("2") }
                if text.hasPrefix("42") { self.send(#"42["MobileHeartbeatAckV1",true]"#) }
                self.read(connection)
            }
        }
    }
}

extension MobilePresenceTests {
    @Test @MainActor func appSendsHeartbeatsAndRespondsToPing() async throws {
        let server = try PresenceLoopback()
        let presence = MobilePresence()
        defer { presence.stop(); server.connection?.cancel(); server.listener.cancel() }
        for _ in 0..<100 where (server.listener.port?.rawValue ?? 0) == 0 { try await Task.sleep(for: .milliseconds(20)) }
        let port = try #require(server.listener.port)
        try #require(port.rawValue != 0)
        let endpoint = try #require(URL(string: "http://127.0.0.1:\(port.rawValue)/api"))
        let controller = AppSessionController(transfers: nil, networkMonitoringEnabled: false)
        presence.connect(session: .fixture, endpoint: endpoint, controller: controller)
        for _ in 0..<100 where !server.frames.contains("3") { try await Task.sleep(for: .milliseconds(40)) }
        #expect(server.frames.contains("3"))
        presence.setForeground(false)
        try await Task.sleep(for: .milliseconds(5400))
        let beats = server.frames.filter { $0.hasPrefix("42[\"MobileHeartbeatV1\"") }
        #expect(beats.count == 2)
        #expect(beats.first?.contains("foreground") == true)
        #expect(beats.last?.contains("background") == true)
        server.connection?.cancel()
        for _ in 0..<150 where server.frames.filter({ $0 == "40" }).count < 2 {
            try await Task.sleep(for: .milliseconds(40))
        }
        #expect(server.frames.filter { $0 == "40" }.count == 2)
        withExtendedLifetime(controller) {}
    }
}
#endif
