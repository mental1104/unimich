import Foundation
import UIKit

/// 只使用 Engine.IO 4 的 WebSocket 文本传输和 Socket.IO 默认命名空间。
@MainActor
final class MobilePresence {
    private var connection: Task<Void, Never>?
    private var socket: URLSessionWebSocketTask?
    private var endpoint: URL?
    private var account: AccountSession?
    private var foreground = true
    private var joined = false
    private var pending = [String: Date]()
    private var changedIDs = Set<String>()
    private var changedMonths = Set<String>()
    private var refresh: Task<Void, Never>?
    private var refreshNeeded = false
    private var drain: Task<Void, Never>?
    private var generation = 0
    private var lastAck = ContinuousClock.now
    private let transport = URLSession(configuration: .ephemeral)

    nonisolated static func request(endpoint: URL, token: String) -> URLRequest? {
        guard var parts = URLComponents(url: endpoint, resolvingAgainstBaseURL: false),
              let scheme = parts.scheme?.lowercased(), ["https", "http"].contains(scheme),
              parts.host != nil, parts.user == nil, parts.password == nil, !token.isEmpty else { return nil }
        parts.scheme = scheme == "https" ? "wss" : "ws"
        let base = parts.percentEncodedPath.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        parts.percentEncodedPath = base.isEmpty ? "/socket.io/" : "/" + base + "/socket.io/"
        parts.query = "EIO=4&transport=websocket"
        parts.fragment = nil
        guard let url = parts.url else { return nil }
        var request = URLRequest(url: url)
        request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        return request
    }

    nonisolated static func upload(_ frame: String, owner: String) -> (String, Date)? {
        guard frame.hasPrefix("42"),
              let array = try? JSONSerialization.jsonObject(with: Data(frame.dropFirst(2).utf8)) as? [Any],
              array.count == 2, array[0] as? String == "on_upload_success",
              let asset = array[1] as? [String: Any], asset["ownerId"] as? String == owner,
              let id = asset["id"] as? String, UUID(uuidString: id) != nil,
              let timestamp = asset["updatedAt"] as? String,
              let date = (try? Date(timestamp, strategy: .iso8601.time(includingFractionalSeconds: true))) ??
                  (try? Date(timestamp, strategy: .iso8601)) else { return nil }
        return (id, date)
    }

    nonisolated static func change(_ frame: String) -> (id: String, month: String?)? {
        guard frame.hasPrefix("42[\"MobileAssetChangedV1\""),
              let array = try? JSONSerialization.jsonObject(with: Data(frame.dropFirst(2).utf8)) as? [Any],
              array.count == 2, let asset = array[1] as? [String: Any],
              let id = asset["id"] as? String, UUID(uuidString: id) != nil else { return nil }
        return (id.lowercased(), asset["month"] as? String)
    }

    func stop() {
        refresh?.cancel()
        refresh = nil
        changedIDs.removeAll()
        changedMonths.removeAll()
        generation &+= 1
        connection?.cancel()
        socket?.cancel(with: .goingAway, reason: nil)
        drain?.cancel()
        drain = nil
        connection = nil
        socket = nil
        endpoint = nil
        account = nil
        pending.removeAll()
        refreshNeeded = false
    }

    func setForeground(_ active: Bool) {
        foreground = active
        if active, lastAck.duration(to: .now) >= .seconds(15) {
            socket?.cancel(with: .goingAway, reason: nil)
        }
    }

    func connect(session: AccountSession, endpoint: URL, controller: AppSessionController) {
        if self.endpoint == endpoint, account == session, connection != nil {
            schedule(controller)
            return
        }
        stop()
        guard let request = Self.request(endpoint: endpoint, token: session.accessToken) else { return }
        self.endpoint = endpoint
        account = session
        let current = generation
        connection = Task { [weak self, weak controller] in
            var delay = 1
            var connectedBefore = false
            while !Task.isCancelled, let self, controller != nil, generation == current {
                let ws = transport.webSocketTask(with: request)
                socket = ws
                ws.resume()
                lastAck = .now
                joined = false
                let heartbeat = Task { [weak self, weak controller] in
                    while !Task.isCancelled, let self, socket === ws {
                        if lastAck.duration(to: .now) >= .seconds(15) {
                            ws.cancel(with: .goingAway, reason: nil)
                            return
                        }
                        if controller == nil { ws.cancel(with: .goingAway, reason: nil); return }
                        if joined {
                            do { try await beat(ws) }
                            catch { ws.cancel(with: .goingAway, reason: nil); return }
                        }
                        try await Task.sleep(for: .seconds(5))
                    }
                }
                do {
                    while !Task.isCancelled, socket === ws {
                        let message = try await ws.receive()
                        guard socket === ws, let controller, case let .string(text) = message else { break }
                        if text.hasPrefix("0{") { try await ws.send(.string("40")) }
                        else if text == "2" { try await ws.send(.string("3")) }
                        else if text.hasPrefix("40") { joined = true; try await beat(ws) }
                        else if text.hasPrefix("42[\"MobileHeartbeatAckV1\"") {
                            lastAck = .now
                            delay = 1
                            connectedBefore = true
                            if refreshNeeded || !pending.isEmpty { schedule(controller) }
                        } else if text.hasPrefix("41") || text.hasPrefix("42[\"on_session_delete\"") {
                            break
                        } else if let change = Self.change(text) {
                            changedIDs.insert(change.id)
                            if let month = change.month { changedMonths.insert(month) }
                            refreshNeeded = true
                            schedule(controller)
                        } else if let (id, date) = Self.upload(text, owner: session.userID) {
                            changedIDs.insert(id.lowercased())
                            if pending.count < 256 || pending[id] != nil { pending[id] = date }
                            refreshNeeded = true
                            schedule(controller)
                        }
                    }
                } catch { /* 网络中断后仅重连当前已验证的账号及路由。 */ }
                heartbeat.cancel()
                ws.cancel(with: .goingAway, reason: nil)
                guard generation == current, !Task.isCancelled else { return }
                if connectedBefore { refreshNeeded = true }
                try? await Task.sleep(for: .seconds(delay))
                delay = min(delay * 2, 30)
            }
        }
    }

    private func beat(_ ws: URLSessionWebSocketTask) async throws {
        var info = utsname()
        uname(&info)
        let machine = withUnsafeBytes(of: &info.machine) { String(decoding: $0.prefix { $0 != 0 }, as: UTF8.self) }
        let device = UIDevice.current
        let values = ["model": ProcessInfo.processInfo.environment["SIMULATOR_MODEL_IDENTIFIER"] ?? machine,
                      "system": device.systemName + " " + device.systemVersion,
                      "version": Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "",
                      "state": foreground ? "foreground" : "background"]
        let data = try JSONSerialization.data(withJSONObject: ["MobileHeartbeatV1", values] as [Any])
        try await ws.send(.string("42" + String(decoding: data, as: UTF8.self)))
    }

    private func schedule(_ controller: AppSessionController) {
        let current = generation
        // 索引通知不排在图片下载后面。连续写入期间每个窗口最多启动一次刷新。
        if refreshNeeded, refresh == nil {
            refresh = Task { [weak self, weak controller] in
                try? await Task.sleep(for: .milliseconds(250))
                guard let self, generation == current, !Task.isCancelled else { return }
                refresh = nil
                guard let controller, let account, let endpoint,
                      controller.canRefreshFromSocket(account, endpoint: endpoint),
                      controller.refreshIndexFromSocket(ids: changedIDs, months: changedMonths) else { return }
                changedIDs.removeAll()
                changedMonths.removeAll()
                refreshNeeded = false
            }
        }
        guard drain == nil, !pending.isEmpty else { return }
        drain = Task { [weak self, weak controller] in
            guard let self else { return }
            defer { if generation == current { drain = nil } }
            while generation == current, !Task.isCancelled, let controller,
                  !pending.isEmpty {
                try? await Task.sleep(for: .milliseconds(250))
                guard !Task.isCancelled, generation == current, let account, let endpoint,
                      controller.canRefreshFromSocket(account, endpoint: endpoint) else { return }
                let batch = Array(pending.prefix(8))
                if batch.isEmpty { return }
                for (id, date) in batch {
                    guard !Task.isCancelled, generation == current,
                          controller.canRefreshFromSocket(account, endpoint: endpoint) else { return }
                    if pending[id] == date { pending[id] = nil }
                    await controller.media.fetchReadyThumbnail(id: id, updatedAt: date)
                }
            }
        }
    }
}
