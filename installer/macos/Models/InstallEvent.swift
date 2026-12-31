import Foundation

struct InstallEvent: Decodable {
    let schema_version: Int
    let stage: String
    let status: String
    let reason: String?
    let target_version: String
    let architecture: String
    let runtime_path: String?
    let existing_paths: [String]?
    let service_ready: Bool
    let reply_verified: Bool
    let qr_image: String?
    let project: String?
    let bot_name: String?
    let chat_url: String?
}
