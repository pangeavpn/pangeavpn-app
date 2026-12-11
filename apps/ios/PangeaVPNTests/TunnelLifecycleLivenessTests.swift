import XCTest
@testable import PangeaVPN

final class TunnelLifecycleLivenessTests: XCTestCase {
    func testStaleHandshakeReconnectsOnceTheStartGraceIsOver() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 200)
        rig.ticker.advance(by: 15)
        XCTAssertEqual(rig.clock.pending, [])
        rig.ticker.advance(by: 15)
        XCTAssertEqual(rig.clock.pending, [0])
        XCTAssertEqual(rig.events, [.reconnecting])
        rig.handshake(agedBy: 1)
        rig.clock.advance(by: 0)
        XCTAssertEqual(rig.core.calls, ["networkChanged", "reload", "stop", "start(7)"])
        XCTAssertEqual(rig.events, [.reconnecting, .restored])
        XCTAssertEqual(rig.ticker.pending, [LivenessPolicy.checkInterval])
    }

    func testFreshHandshakeNeverReconnects() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 100)
        rig.ticker.advance(by: 600)
        XCTAssertEqual(rig.clock.pending, [])
        XCTAssertEqual(rig.core.calls, [])
        XCTAssertEqual(rig.ticker.pending.count, 1)
    }

    func testAFreshHandshakeIsLookedAtOnceAMinuteAtMost() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 10)
        rig.ticker.advance(by: LivenessPolicy.grace)
        let afterGrace = rig.host.memoryReads
        rig.ticker.advance(by: 600)
        XCTAssertEqual(rig.host.memoryReads, afterGrace + 10)
    }

    // The wall clock runs with the ticker here, as on a device that stays awake.
    func testAHandshakeThatStopsRenewingIsCaughtAsSoonAsBefore() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 0)
        var waited: TimeInterval = 0
        while rig.clock.pending.isEmpty, waited < 600 {
            rig.wall.now += 1
            rig.ticker.advance(by: 1)
            waited += 1
        }
        XCTAssertGreaterThan(waited, LivenessPolicy.staleAfter)
        XCTAssertLessThanOrEqual(waited, LivenessPolicy.staleAfter + LivenessPolicy.checkInterval)
        XCTAssertEqual(rig.events, [.reconnecting])
    }

    func testEveryTickLogsAvailableMemory() {
        let rig = LifecycleRig().running(on: "wifi")
        let atStart = rig.host.memoryReads
        rig.ticker.advance(by: 45)
        XCTAssertEqual(rig.host.memoryReads, atStart + 3)
    }

    func testNoHandshakeYetIsNotStale() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.ticker.advance(by: 600)
        XCTAssertEqual(rig.clock.pending, [])
    }

    func testWakeAfterALongSleepRenewsTheKeysAtOnce() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 3_600)
        rig.lifecycle.wake()
        XCTAssertEqual(rig.core.calls, ["rekey"])
        rig.handshake(agedBy: 0)
        rig.ticker.advance(by: 45)
        XCTAssertEqual(rig.clock.pending, [])
        XCTAssertEqual(rig.events, [])
    }

    func testRenewedKeysWithNoHandshakeReconnectWithinSeconds() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 3_600)
        rig.lifecycle.wake()
        rig.ticker.advance(by: WakeRekey.confirmWithin - 1)
        XCTAssertEqual(rig.clock.pending, [])
        rig.ticker.advance(by: 1)
        XCTAssertEqual(rig.clock.pending, [0])
        XCTAssertEqual(rig.events, [.reconnecting])
    }

    func testWakeOnYoungKeysRenewsThemOnceDue() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 10)
        rig.ticker.advance(by: 100)
        rig.lifecycle.wake()
        XCTAssertEqual(rig.ticker.pending.sorted(), [17, 32, 50, 110])
        rig.ticker.advance(by: 109)
        XCTAssertEqual(rig.core.calls, [])
        XCTAssertEqual(rig.clock.pending, [])
        rig.ticker.advance(by: 1)
        XCTAssertEqual(rig.core.calls, ["rekey"])
    }

    func testWakeBeforeAnyHandshakeLeavesTheKeysAlone() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.lifecycle.wake()
        rig.ticker.advance(by: 200)
        XCTAssertEqual(rig.core.calls, [])
    }

    func testRecoveryCancelsAPendingRenewal() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.handshake(agedBy: 10)
        rig.lifecycle.wake()
        rig.path("cell")
        rig.clock.advance(by: 1.5)
        rig.core.clearCalls()
        rig.ticker.advance(by: 120)
        XCTAssertFalse(rig.core.calls.contains("rekey"))
    }

    func testRecoveryStopsLivenessChecksUntilTheTunnelIsBack() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.core.startFailures = 1_000
        rig.path("cell")
        XCTAssertEqual(rig.ticker.pending, [])
        rig.lifecycle.wake()
        XCTAssertEqual(rig.ticker.pending, [])
    }

    func testStaleCheckRightAfterAReconnectIsInGrace() {
        let rig = LifecycleRig().running(on: "wifi")
        rig.ticker.advance(by: 60)
        rig.path("cell")
        rig.clock.advance(by: 1.5)
        rig.handshake(agedBy: 500)
        rig.ticker.advance(by: 15)
        XCTAssertEqual(rig.clock.pending, [])
        rig.ticker.advance(by: 15)
        XCTAssertEqual(rig.clock.pending, [0])
    }
}
