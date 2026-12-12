import AuthenticationServices
import XCTest
@testable import PangeaVPN

private let signedIn = Session(email: "", name: "", servers: [])
private let appToken = "pgt1_WlpaWlpaWlpaWlpaWlpaWlpaWlpaWlpaWlpaWlpaWlo"
private let callback = "pangeavpn://signin?code=7K3MQ9XA2P&state=abc"

@MainActor
private final class FakeWebSheet: WebSignInPresenting {
    var outcome: WebSignInOutcome
    private(set) var opened: [String] = []
    // Runs while the sheet is up, to stand in for whatever else the app does meanwhile.
    var whileOpen: (() async -> Void)?

    init(_ outcome: WebSignInOutcome) { self.outcome = outcome }

    func present(url: URL, callbackScheme: String) async -> WebSignInOutcome {
        opened.append("\(callbackScheme) \(url.absoluteString)")
        await whileOpen?()
        return outcome
    }
}

@MainActor
final class BrowserSignInTests: XCTestCase {
    private func returned() -> FakeWebSheet {
        FakeWebSheet(.returned(URL(string: callback)!))
    }

    private func browserCore(login: Result<Session, CoreError> = .success(signedIn)) -> FakeCore {
        let core = FakeCore()
        core.browserRedeemResult = .success(appToken)
        core.loginResult = login
        core.signedInWithBrowserValue = true
        return core
    }

    private func makeStore(_ core: FakeCore, _ authenticator: FakeAuthenticator = FakeAuthenticator(.passed)) -> SessionStore {
        SessionStore(core: core, tunnel: FakeTunnel(), authenticator: authenticator)
    }

    func testTheSheetsAnswerBecomesThisAppsOwnSignIn() async {
        let core = browserCore()
        let sheet = returned()
        let store = makeStore(core)
        await store.browserSignIn(using: sheet)
        XCTAssertEqual(sheet.opened, ["pangeavpn https://pangeavpn.org/app/link-desktop?k=key&s=state&r=ios"])
        // The token goes to the core as it came: an account number's clean-up would mangle it.
        XCTAssertEqual(core.calls, [
            "browserSignInStart", "browserSignInRedeem(\(callback))", "login(\(appToken))", "subscription",
        ])
        XCTAssertEqual(store.session, signedIn)
        XCTAssertTrue(store.signedInWithBrowser)
        XCTAssertFalse(store.browserSigningIn)
        XCTAssertNil(store.loginError)
    }

    func testClosingTheSheetCancelsQuietly() async {
        let core = browserCore()
        let store = makeStore(core)
        await store.browserSignIn(using: FakeWebSheet(.cancelled))
        XCTAssertEqual(core.calls, ["browserSignInStart", "browserSignInCancel"])
        XCTAssertNil(store.session)
        XCTAssertNil(store.loginError)
        XCTAssertFalse(store.browserSigningIn)
    }

    func testASheetThatCouldNotOpenSaysSo() async {
        let core = browserCore()
        let store = makeStore(core)
        await store.browserSignIn(using: FakeWebSheet(.failed))
        XCTAssertEqual(core.calls, ["browserSignInStart", "browserSignInCancel"])
        XCTAssertEqual(store.loginError.map(LoginErrorText.kind(of:)), .browserUnavailable)
    }

    func testAStartTheCoreRefusesNeverOpensTheSheet() async {
        let core = browserCore()
        core.browserStartResult = .failure(CoreError(message: "not initialized"))
        let sheet = returned()
        let store = makeStore(core)
        await store.browserSignIn(using: sheet)
        XCTAssertTrue(sheet.opened.isEmpty)
        XCTAssertEqual(store.loginError, "not initialized")
    }

    func testARefusedCodeShowsTheErrorAndSignsNothingIn() async {
        let core = browserCore()
        core.browserRedeemResult = .failure(CoreError(message: "BROWSER_SIGNIN_INVALID: the sign-in code was not accepted"))
        let store = makeStore(core)
        await store.browserSignIn(using: returned())
        XCTAssertEqual(core.calls, ["browserSignInStart", "browserSignInRedeem(\(callback))"])
        XCTAssertEqual(store.loginError.map(LoginErrorText.kind(of:)), .browserInvalid)
        XCTAssertNil(store.session)
    }

    func testAFailedLoginEndsTheTokenItWillNotUse() async {
        let core = browserCore(login: .failure(CoreError(message: "hub unreachable: every connection method failed")))
        let store = makeStore(core)
        await store.browserSignIn(using: returned())
        XCTAssertEqual(Array(core.calls.suffix(2)), ["login(\(appToken))", "revokeAppToken(\(appToken))"])
        XCTAssertEqual(store.loginError.map(LoginErrorText.kind(of:)), .hubUnreachable)
        XCTAssertFalse(store.showDeviceLimit)
        // Nothing is left to retry with.
        await store.retryLogin()
        XCTAssertEqual(core.calls.last, "revokeAppToken(\(appToken))")
    }

    func testTheDeviceLimitKeepsTheTokenForARetry() async {
        let core = browserCore(login: .failure(CoreError(message: "mobile: register device: device limit reached")))
        let store = makeStore(core)
        await store.browserSignIn(using: returned())
        XCTAssertTrue(store.showDeviceLimit)
        XCTAssertFalse(core.calls.contains("revokeAppToken(\(appToken))"))

        core.loginResult = .success(signedIn)
        await store.retryLogin()
        XCTAssertEqual(store.session, signedIn)
        XCTAssertEqual(core.calls.filter { $0 == "login(\(appToken))" }.count, 2)
        XCTAssertFalse(core.calls.contains("revokeAppToken(\(appToken))"))
    }

    func testCancellingOnTheDeviceLimitScreenEndsTheToken() async {
        let core = browserCore(login: .failure(CoreError(message: "mobile: register device: device limit reached")))
        let store = makeStore(core)
        await store.browserSignIn(using: returned())
        await store.signOut()
        XCTAssertEqual(Array(core.calls.suffix(2)), ["logout", "revokeAppToken(\(appToken))"])
        XCTAssertFalse(store.showDeviceLimit)
    }

    // Deregister ends a live session's token in the core; the app must not also send it around.
    func testSigningOutOfALiveBrowserSessionRevokesNothingItself() async {
        let core = browserCore()
        let store = makeStore(core)
        await store.browserSignIn(using: returned())
        await store.signOut()
        XCTAssertEqual(Array(core.calls.suffix(2)), ["deregister", "logout"])
        XCTAssertFalse(store.signedInWithBrowser)
    }

    func testAnAccountNumberSignOutRevokesNothing() async {
        let core = FakeCore()
        core.loginResult = .failure(CoreError(message: "mobile: register device: device limit reached"))
        let store = makeStore(core)
        await store.login("ABCD-EFGH")
        await store.signOut()
        XCTAssertEqual(core.calls.last, "logout")
    }

    func testASignInThatLandsWhileTheSheetIsUpStands() async {
        let core = browserCore()
        let sheet = returned()
        let store = makeStore(core)
        sheet.whileOpen = { await store.login("ABCD-EFGH") }
        await store.browserSignIn(using: sheet)
        XCTAssertEqual(store.session, signedIn)
        XCTAssertFalse(core.calls.contains { $0.hasPrefix("browserSignInRedeem") })
        XCTAssertEqual(core.calls.last, "browserSignInCancel")
    }

    func testASecondTapWhileTheSheetIsUpDoesNothing() async {
        let core = browserCore()
        let sheet = returned()
        let store = makeStore(core)
        sheet.whileOpen = { await store.browserSignIn(using: FakeWebSheet(.cancelled)) }
        await store.browserSignIn(using: sheet)
        XCTAssertEqual(core.calls.filter { $0 == "browserSignInStart" }.count, 1)
        XCTAssertEqual(store.session, signedIn)
    }

    func testABrowserSessionHasNoNumberToReveal() async {
        let core = browserCore()
        core.accountNumberValue = appToken
        let auth = FakeAuthenticator(.passed, core: core)
        let revealed = await makeStore(core, auth).revealAccountNumber()
        XCTAssertNil(revealed)
        XCTAssertTrue(core.calls.isEmpty)
        XCTAssertTrue(auth.reasons.isEmpty)
    }

    func testRestoreLearnsTheSessionCameFromTheBrowser() async {
        let core = browserCore()
        core.restoreResult = .success(signedIn)
        let store = makeStore(core)
        await store.restore()
        XCTAssertTrue(store.signedInWithBrowser)
    }

    func testWhatTheSheetEndedOn() {
        let back = URL(string: callback)!
        XCTAssertEqual(WebSignInOutcome.from(callback: back, error: nil), .returned(back))
        let declined = URL(string: "pangeavpn://signin?error=cancelled&state=abc")!
        XCTAssertEqual(WebSignInOutcome.from(callback: declined, error: nil), .cancelled)
        let closed = NSError(
            domain: ASWebAuthenticationSessionError.errorDomain,
            code: ASWebAuthenticationSessionError.Code.canceledLogin.rawValue)
        XCTAssertEqual(WebSignInOutcome.from(callback: nil, error: closed), .cancelled)
        let broken = NSError(
            domain: ASWebAuthenticationSessionError.errorDomain,
            code: ASWebAuthenticationSessionError.Code.presentationContextNotProvided.rawValue)
        XCTAssertEqual(WebSignInOutcome.from(callback: nil, error: broken), .failed)
        XCTAssertEqual(WebSignInOutcome.from(callback: nil, error: nil), .failed)
    }

    func testBrowserErrorsAreNamedNotQuoted() {
        XCTAssertEqual(LoginErrorText.kind(of: "BROWSER_SIGNIN_EXPIRED: the browser sign-in took too long"), .browserExpired)
        XCTAssertEqual(LoginErrorText.kind(of: "BROWSER_SIGNIN_INVALID: the sealed sign-in did not open"), .browserInvalid)
        XCTAssertEqual(LoginErrorText.kind(of: LoginErrorText.browserUnavailable), .browserUnavailable)
        for raw in ["BROWSER_SIGNIN_EXPIRED: x", "BROWSER_SIGNIN_INVALID: x", LoginErrorText.browserUnavailable] {
            XCTAssertFalse(LoginErrorText.message(for: raw).contains("BROWSER_SIGNIN"), raw)
        }
    }
}
