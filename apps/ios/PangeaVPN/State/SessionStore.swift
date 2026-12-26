import Foundation
import Observation
import os

struct SessionTimeouts: Sendable {
    let deregister: TimeInterval
    let coreWipe: TimeInterval
    let networkSettle: TimeInterval
    let launchRestore: TimeInterval

    // Deregister covers one hub search plus its request; a slot still held then is retried on a later launch.
    // A panic wipe must finish even if the core is stuck; the local cleanup runs either way.
    // A hub search on a dead network can run for minutes; launch waits on it two seconds at most.
    init(
        deregister: TimeInterval = 25, coreWipe: TimeInterval = 3, networkSettle: TimeInterval = 5,
        launchRestore: TimeInterval = 2
    ) {
        self.deregister = deregister
        self.coreWipe = coreWipe
        self.networkSettle = networkSettle
        self.launchRestore = launchRestore
    }

    static let standard = SessionTimeouts()
}

@MainActor
@Observable
final class SessionStore {
    private(set) var session: Session?
    private(set) var subscription: Subscription?
    private(set) var restoring = false
    private(set) var loggingIn = false
    // The web sign-in sheet is up, or what it returned is being traded for this app's own sign-in.
    private(set) var browserSigningIn = false
    // The session holds this app's own sign-in, so there is no account number here to show.
    private(set) var signedInWithBrowser = false
    private(set) var signingOut = false
    private(set) var deletingAccount = false
    // A stored sign-in the hub could not confirm; the app offers a retry rather than sign-in.
    private(set) var restoreFailed = false
    // The app opened on a stored sign-in while the restore still waits on the hub.
    private(set) var settling = false
    var loginError: String?
    var showDeviceLimit = false
    private(set) var devices: [Device] = []
    private(set) var loadingDevices = false
    var deviceError: String?

    // Only an explicit "not entitled" blocks connecting; an unknown answer never does.
    var entitled: Bool { subscription?.entitled != false }

    private let core: any CoreBridge
    private let tunnel: any TunnelControlling
    private let authenticator: any DeviceAuthenticating
    private let wiper: PanicWiper
    private let timeouts: SessionTimeouts
    // Memory only, for the device-limit retry; never persisted.
    @ObservationIgnored private var pendingToken: String?
    // The pending token came from the browser, so giving up on it must also end it on the server.
    @ObservationIgnored private var pendingFromBrowser = false
    @ObservationIgnored private var clientInfoSent = false
    // Bumped when the session clears, so a lookup still in flight for the old account is dropped.
    @ObservationIgnored private var generation = 0

    private static let log = Logger(subsystem: "org.pangeavpn", category: "session")

    init(
        core: any CoreBridge,
        tunnel: any TunnelControlling,
        authenticator: any DeviceAuthenticating = DeviceOwnerAuthenticator(),
        wiper: PanicWiper = .live(),
        timeouts: SessionTimeouts = .standard
    ) {
        self.core = core
        self.tunnel = tunnel
        self.authenticator = authenticator
        self.wiper = wiper
        self.timeouts = timeouts
    }

    // A stored server list opens the app at once; without one the hub gets a short deadline,
    // past which a stored sign-in opens it. The restore still in flight settles it when it lands.
    func restore() async {
        restoring = true
        await sendClientInfoOnce()
        await noteCredentialKind()
        let started = generation
        let stored = await storedServers()
        let pending = Task { await restoreOutcome() }
        if !stored.isEmpty {
            Self.log.info("opening with the stored server list, refreshing it behind")
            return openSettling(Session(email: "", name: "", servers: stored, cached: true), pending, started)
        }
        if let outcome = await BoundedCall.value(of: pending, within: timeouts.launchRestore) {
            await apply(outcome)
            return
        }
        guard await holdsAccount() else {
            await apply(await pending.value)
            return
        }
        Self.log.info("restore still waiting on the hub, opening with the stored sign-in")
        openSettling(Session(email: "", name: "", servers: []), pending, started)
    }

    private func openSettling(_ opened: Session, _ pending: Task<RestoreOutcome, Never>, _ started: Int) {
        session = opened
        restoreFailed = false
        restoring = false
        settling = true
        Task { await settleLateRestore(pending, started: started) }
    }

    // Read before the restore starts, so a hub search never holds it up.
    private func storedServers() async -> [Server] {
        let core = self.core
        return (try? await CoreQueue.run { try core.cachedServers() }) ?? []
    }

    private func apply(_ outcome: RestoreOutcome) async {
        session = outcome.session
        restoring = false
        switch outcome {
        case .restored:
            restoreFailed = false
            await loadSubscription()
        case .signedOut:
            restoreFailed = false
            // A profile left behind would let Connect On Demand start a tunnel that fails signed out.
            await tunnel.removeConfiguration()
        case .failed:
            restoreFailed = true
        }
    }

    // The app is already open, so only a session the core no longer holds takes it away.
    private func settleLateRestore(_ pending: Task<RestoreOutcome, Never>, started: Int) async {
        let outcome = await pending.value
        guard started == generation else { return }
        // Cleared in the same turn as the session update, so watchers see both together.
        settling = false
        switch outcome {
        case .restored(let restored):
            session = restored
            await loadSubscription()
        case .signedOut:
            await endLateRestore()
        case .failed:
            // A hub answer that ended the session signs the core out, so the app follows it.
            guard await holdsAccount() else {
                await endLateRestore()
                return
            }
            await loadSubscription()
        }
    }

    private func endLateRestore() async {
        clearSession()
        await tunnel.disconnect()
        await tunnel.removeConfiguration()
    }

    private func holdsAccount() async -> Bool {
        let core = self.core
        let stored = await CoreQueue.perform { core.accountNumber() }
        return !stored.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    // A second tap while one login is in flight would register the device twice.
    func login(_ raw: String) async {
        guard !loggingIn else { return }
        let token = AccountNumber.normalize(raw)
        guard !token.isEmpty else {
            loginError = String(localized: "login_empty_account", defaultValue: "Enter your account number")
            return
        }
        pendingToken = token
        pendingFromBrowser = false
        await attemptLogin(token)
    }

    // The website approves in the sheet and the app gets its own sign-in, never the account number.
    func browserSignIn(using sheet: any WebSignInPresenting) async {
        guard !loggingIn, !browserSigningIn, session == nil else { return }
        browserSigningIn = true
        defer { browserSigningIn = false }
        loginError = nil
        let core = self.core
        let started = generation
        let request: BrowserSignIn
        do {
            request = try await CoreQueue.run { try core.browserSignInStart() }
        } catch {
            loginError = error.localizedDescription
            return
        }
        let outcome: WebSignInOutcome
        if let page = URL(string: request.url) {
            outcome = await sheet.present(url: page, callbackScheme: request.callbackScheme)
        } else {
            outcome = .failed
        }
        // A purchase can sign the app in while the sheet is up; that sign-in stands.
        guard case .returned(let callback) = outcome, started == generation, session == nil, !loggingIn else {
            await CoreQueue.perform { core.browserSignInCancel() }
            if outcome == .failed, session == nil { loginError = LoginErrorText.browserUnavailable }
            return
        }
        let token: String
        do {
            token = try await CoreQueue.run { try core.browserSignInRedeem(callbackURL: callback.absoluteString) }
        } catch {
            if session == nil { loginError = error.localizedDescription }
            return
        }
        guard started == generation, session == nil, !loggingIn else {
            await discard(token)
            return
        }
        pendingToken = token
        pendingFromBrowser = true
        await attemptLogin(token)
        // Only the device limit keeps the token for a retry; any other failure ends this sign-in.
        guard session == nil, !showDeviceLimit else { return }
        pendingToken = nil
        pendingFromBrowser = false
        browserSigningIn = false
        await discard(token)
    }

    func retryLogin() async {
        guard !loggingIn, let token = pendingToken else { return }
        await attemptLogin(token)
    }

    // The profile goes before the license, so nothing can start a tunnel that would fail signed out.
    func signOut() async {
        guard !signingOut, !deletingAccount else { return }
        signingOut = true
        // Signing out starts now, not when it finishes: a launch restore landing while the
        // tunnel and slot are let go would otherwise put the session back and fetch its plan.
        generation += 1
        let holdsSlot = session != nil
        // Cancelling on the device-limit screen gives up a browser sign-in that never became a session.
        let abandoned = pendingFromBrowser ? pendingToken : nil
        await tunnel.disconnect()
        await tunnel.removeConfiguration()
        clearNotifications()
        // Cancelling on the device-limit screen has no registered slot to free.
        if holdsSlot {
            await NetworkPath.waitUntilUsable(within: timeouts.networkSettle)
            await deregister()
        }
        let core = self.core
        await CoreQueue.perform { core.logout() }
        clearSession()
        signingOut = false
        if let abandoned { await discard(abandoned) }
    }

    // The tunnel stays up until the hub confirms, so a refused delete leaves the user as they were.
    // The core wipes its own session once the hub agrees; this clears what the app holds.
    func deleteAccount() async -> Bool {
        guard !deletingAccount, !signingOut else { return false }
        deletingAccount = true
        defer { deletingAccount = false }
        let core = self.core
        do {
            try await CoreQueue.run { try core.deleteAccount() }
        } catch {
            Self.log.error("delete account failed (\(error.logCode, privacy: .public)): \(error.localizedDescription, privacy: .private)")
            // A hub answer that the session is dead signs the core out anyway, so the app follows it.
            let stored = await CoreQueue.perform { core.accountNumber() }
            if stored.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { await endDeletedSession() }
            return false
        }
        await endDeletedSession()
        return true
    }

    private func endDeletedSession() async {
        await tunnel.disconnect()
        await tunnel.removeConfiguration()
        clearNotifications()
        clearSession()
    }

    // A wipe an earlier launch did not finish.
    var wipePending: Bool { wiper.pending }

    // Connection alerts name the VPN and when it was used, so none outlives the session.
    func clearNotifications() {
        wiper.clearNotifications()
    }

    // Panic: local only, because speed and leaving nothing behind matter more than freeing the slot.
    // What is stored goes before anything that waits, as the app can be closed at any of those.
    func wipe() async {
        wiper.begin()
        wiper.run()
        await tunnel.disconnect()
        await tunnel.removeConfiguration()
        let core = self.core
        let outcome = await BoundedCall.run(timeout: timeouts.coreWipe) { try core.wipe() }
        report("core wipe", outcome)
        // Again, for what the tunnel or the core wrote while stopping.
        if wiper.run() { wiper.finish() }
        wiper.clearNotifications()
        clearSession()
    }

    func loadSubscription() async {
        _ = await fetchSubscription()
    }

    // False when no answer came back: the hub refused, or was unreachable with nothing cached.
    @discardableResult
    func refreshSubscription() async -> Bool {
        await fetchSubscription()
    }

    func loadDevices() async {
        loadingDevices = true
        deviceError = nil
        let started = generation
        let core = self.core
        do {
            let listed = try await CoreQueue.run { try core.listDevices() }
            if started == generation { devices = listed }
        } catch {
            if started == generation { deviceError = LoginErrorText.general(for: error.localizedDescription) }
        }
        loadingDevices = false
    }

    func removeDevice(_ id: String) async {
        deviceError = nil
        let core = self.core
        do {
            try await CoreQueue.run { try core.removeDevice(id: id) }
        } catch {
            deviceError = LoginErrorText.general(for: error.localizedDescription)
            return
        }
        await loadDevices()
    }

    func renameDevice(_ id: String, to name: String) async -> Bool {
        deviceError = nil
        guard let trimmed = DeviceRename.validated(name) else {
            deviceError = DeviceRename.lengthMessage
            return false
        }
        let core = self.core
        do {
            let stored = try await CoreQueue.run { try core.renameDevice(id: id, name: trimmed) }
            let shown = stored.isEmpty ? trimmed : stored
            devices = devices.map { $0.id == id ? $0.renamed(shown) : $0 }
            return true
        } catch {
            Self.log.error("rename failed (\(error.logCode, privacy: .public)): \(error.localizedDescription, privacy: .private)")
            deviceError = DeviceRename.message(for: error)
            return false
        }
    }

    // The account number is the sign-in credential, so the phone's owner must confirm first.
    func revealAccountNumber() async -> String? {
        let reason = String(localized: "session_reveal_reason", defaultValue: "Confirm it's you to see your account number.")
        let core = self.core
        // This app's own sign-in is a credential too, and not one to show or copy.
        guard !(await CoreQueue.perform { core.signedInWithBrowser() }) else { return nil }
        let outcome = await authenticator.authenticate(reason: reason)
        guard outcome != .denied else { return nil }
        let number = await CoreQueue.perform { core.accountNumber() }
        let trimmed = number.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private func sendClientInfoOnce() async {
        guard !clientInfoSent else { return }
        clientInfoSent = true
        let info = ClientInfo.current()
        let core = self.core
        await CoreQueue.perform { core.setClientInfo(appVersion: info.app, osVersion: info.system) }
    }

    private func noteCredentialKind() async {
        let core = self.core
        signedInWithBrowser = await CoreQueue.perform { core.signedInWithBrowser() }
    }

    // Best effort: a token this misses still ends with the account's "sign out everywhere".
    private func discard(_ token: String) async {
        let core = self.core
        let outcome = await BoundedCall.run(timeout: timeouts.deregister, on: .global(qos: .utility)) {
            core.revokeAppToken(token)
        }
        report("revoke browser sign-in", outcome)
    }

    private func fetchSubscription() async -> Bool {
        let started = generation
        let core = self.core
        do {
            let answer = try await CoreQueue.run { try core.subscription() }
            guard started == generation else { return false }
            subscription = answer
            return true
        } catch {
            Self.log.error("subscription failed (\(error.logCode, privacy: .public)): \(error.localizedDescription, privacy: .private)")
            return false
        }
    }

    // A failure or timeout keeps the identity, and the core keeps the slot to free on a later try.
    private func deregister() async {
        let core = self.core
        let outcome = await BoundedCall.run(timeout: timeouts.deregister) { try core.deregister() }
        report("deregister", outcome)
    }

    // Frees a device slot an earlier sign-out could not; the core skips it while a sign-in runs.
    func retryPendingDeregistration() async {
        let core = self.core
        let outcome = await BoundedCall.run(timeout: timeouts.deregister, on: .global(qos: .utility)) {
            try core.retryPendingDeregister()
        }
        report("pending deregister", outcome)
    }

    private func report(_ step: String, _ outcome: BoundedCall.Outcome) {
        switch outcome {
        case .finished:
            return
        case .timedOut:
            Self.log.info("\(step, privacy: .public) timed out, carrying on")
        case .failed(let code, let message):
            Self.log.error("\(step, privacy: .public) failed (\(code, privacy: .public)): \(message, privacy: .private)")
        }
    }

    private func clearSession() {
        generation += 1
        session = nil
        restoreFailed = false
        settling = false
        subscription = nil
        devices = []
        showDeviceLimit = false
        loginError = nil
        deviceError = nil
        pendingToken = nil
        pendingFromBrowser = false
        signedInWithBrowser = false
    }

    private func restoreOutcome() async -> RestoreOutcome {
        let core = self.core
        do {
            let restored = try await CoreQueue.run { try core.restoreSession() }
            return .restored(restored)
        } catch let error as CoreError where Self.isSignedOut(error) {
            Self.log.info("no stored session")
            return .signedOut
        } catch {
            Self.log.error("restore failed: \(error.localizedDescription, privacy: .private)")
            return .failed
        }
    }

    private static func isSignedOut(_ error: CoreError) -> Bool {
        (TunnelStart.mapRestoreError(error) as? TunnelStartError) == .signedOut
    }

    private func attemptLogin(_ token: String) async {
        loggingIn = true
        loginError = nil
        let core = self.core
        do {
            let signedIn = try await CoreQueue.run { try core.login(token: token) }
            loggingIn = false
            pendingToken = nil
            pendingFromBrowser = false
            showDeviceLimit = false
            restoreFailed = false
            session = signedIn
            await noteCredentialKind()
            await loadSubscription()
        } catch {
            loggingIn = false
            showLoginFailure(error.localizedDescription)
        }
    }

    // Other errors leave showDeviceLimit alone: a failed retry stays on that screen, which shows loginError.
    private func showLoginFailure(_ message: String) {
        if DeviceLimit.isDeviceLimit(message) {
            showDeviceLimit = true
        } else {
            loginError = message
        }
    }
}

private enum RestoreOutcome {
    case restored(Session)
    // The core holds no session, as opposed to one it could not check just now.
    case signedOut
    case failed

    var session: Session? {
        if case .restored(let session) = self { return session }
        return nil
    }
}

private extension Device {
    func renamed(_ name: String) -> Device {
        Device(id: id, friendlyName: name, createdAt: createdAt, status: status, current: current)
    }
}
