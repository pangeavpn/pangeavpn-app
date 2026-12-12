import AuthenticationServices
import UIKit

enum WebSignInOutcome: Equatable, Sendable {
    case returned(URL)
    case cancelled
    case failed

    // The website's own Cancel comes back on the app's scheme as error=cancelled, like closing the sheet.
    static func from(callback: URL?, error: Error?) -> WebSignInOutcome {
        if let callback {
            let items = URLComponents(url: callback, resolvingAgainstBaseURL: false)?.queryItems ?? []
            return items.contains { $0.name == "error" } ? .cancelled : .returned(callback)
        }
        guard let failure = error as NSError? else { return .failed }
        let closed = failure.domain == ASWebAuthenticationSessionError.errorDomain
            && failure.code == ASWebAuthenticationSessionError.Code.canceledLogin.rawValue
        return closed ? .cancelled : .failed
    }
}

@MainActor
protocol WebSignInPresenting: AnyObject {
    func present(url: URL, callbackScheme: String) async -> WebSignInOutcome
}

// The system web sign-in sheet. It browses privately, so the website session it makes ends with the sheet.
@MainActor
final class WebSignInSheet: NSObject, WebSignInPresenting {
    private var running: ASWebAuthenticationSession?

    func present(url: URL, callbackScheme: String) async -> WebSignInOutcome {
        let outcome: WebSignInOutcome = await withCheckedContinuation { continuation in
            let once = WebSignInAnswer(continuation)
            let session = ASWebAuthenticationSession(url: url, callbackURLScheme: callbackScheme) { callback, error in
                once.resume(WebSignInOutcome.from(callback: callback, error: error))
            }
            session.presentationContextProvider = self
            session.prefersEphemeralWebBrowserSession = true
            running = session
            if !session.start() { once.resume(.failed) }
        }
        running = nil
        return outcome
    }
}

extension WebSignInSheet: ASWebAuthenticationPresentationContextProviding {
    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        let windows = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
            .flatMap(\.windows)
        return windows.first(where: \.isKeyWindow) ?? windows.first ?? ASPresentationAnchor()
    }
}

// A sheet that fails to start may or may not also call back, so only the first answer counts.
private final class WebSignInAnswer: @unchecked Sendable {
    private let lock = NSLock()
    private var continuation: CheckedContinuation<WebSignInOutcome, Never>?

    init(_ continuation: CheckedContinuation<WebSignInOutcome, Never>) {
        self.continuation = continuation
    }

    func resume(_ outcome: WebSignInOutcome) {
        let pending: CheckedContinuation<WebSignInOutcome, Never>? = lock.withLock {
            let current = continuation
            continuation = nil
            return current
        }
        pending?.resume(returning: outcome)
    }
}
