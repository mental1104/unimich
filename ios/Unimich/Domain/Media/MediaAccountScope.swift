import CryptoKit
import Foundation

nonisolated struct MediaAccountScope: Hashable, Sendable {
    let serverIdentity: String
    let userID: String

    init(session: AccountSession) {
        serverIdentity = session.cacheServerIdentity ?? Self.canonicalServerIdentity(session.apiURL)
        userID = session.userID
    }

    var cacheNamespace: String {
        let digest = SHA256.hash(data: Data("\(serverIdentity)|\(userID)".utf8))
        // 缓存键必须逐字节兼容旧格式；直接写十六进制，避免图片热路径反复进入 Foundation 格式化。
        let digits = Array("0123456789abcdef".utf8)
        var bytes: [UInt8] = []
        bytes.reserveCapacity(64)
        for byte in digest {
            bytes.append(digits[Int(byte >> 4)])
            bytes.append(digits[Int(byte & 15)])
        }
        return String(decoding: bytes, as: UTF8.self)
    }

    static func canonicalServerIdentity(_ url: URL) -> String {
        var components = URLComponents(url: url, resolvingAgainstBaseURL: false)
        let scheme = components?.scheme?.lowercased()
        let host = components?.host?.lowercased()
        components?.scheme = scheme
        components?.host = host
        components?.query = nil
        components?.fragment = nil
        if components?.path.hasSuffix("/") == true {
            components?.path.removeLast()
        }
        return components?.url?.absoluteString ?? url.absoluteString
    }
}
