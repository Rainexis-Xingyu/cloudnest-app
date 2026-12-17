import AVKit
import SwiftUI

struct VideoPlaybackSheet: View {
    let session: SessionState
    let file: FileItem
    @Environment(\.dismiss) private var dismiss
    @State private var stream: VideoStream?
    @State private var player: AVPlayer?
    @State private var failure: String?

    var body: some View {
        VStack(alignment: .leading) {
            HStack {
                Text(file.filename).font(.headline).lineLimit(1)
                Text("版本 \(file.currentVersion)").foregroundStyle(.secondary)
                Spacer()
                Button("关闭") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            if let failure {
                ContentUnavailableView("无法播放视频", systemImage: "video.slash", description: Text(failure))
            } else if let player, let item = player.currentItem {
                MoviePlayerView(player: player)
                    .onReceive(item.publisher(for: \.status)) { status in
                        if status == .failed { fail("请检查文件格式和网络连接，或下载后在本机打开。") }
                    }
                    .onReceive(NotificationCenter.default.publisher(for: AVPlayerItem.failedToPlayToEndTimeNotification, object: item)) { _ in
                        fail("视频播放中断，请重新打开。")
                    }
            } else {
                ProgressView("正在读取视频…").frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .padding().frame(minWidth: 520, idealWidth: 720, minHeight: 340, idealHeight: 480)
        .onAppear {
            do {
                let source = try VideoStream(session: session, file: file, version: file.currentVersion)
                source.onFailure = { message in fail(message) }
                stream = source
                let playback = AVPlayer(playerItem: AVPlayerItem(asset: source.asset))
                playback.allowsExternalPlayback = false
                player = playback
                playback.play()
            } catch { fail(error.localizedDescription) }
        }
        .onChange(of: session.transferIdentity) { close(); dismiss() }
        .onDisappear { close() }
    }

    private func fail(_ message: String) {
        if failure == nil { failure = message }
        close()
    }

    private func close() {
        player?.pause()
        player?.replaceCurrentItem(with: nil)
        player = nil
        stream?.close()
        stream = nil
    }
}

// Use AVKit directly. Creating SwiftUI.VideoPlayer aborted in the Swift
// metadata initializer on macOS 27.2.1 before it could request any bytes.
private struct MoviePlayerView: NSViewRepresentable {
    let player: AVPlayer

    func makeNSView(context: Context) -> AVPlayerView {
        let view = AVPlayerView()
        view.controlsStyle = .inline
        view.allowsPictureInPicturePlayback = false
        view.player = player
        return view
    }

    func updateNSView(_ view: AVPlayerView, context: Context) {
        if view.player !== player { view.player = player }
    }

    static func dismantleNSView(_ view: AVPlayerView, coordinator: ()) {
        view.player = nil
    }
}
