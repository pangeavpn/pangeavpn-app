import XCTest
@testable import PangeaVPN

final class ServerPickTests: XCTestCase {
    private func node(_ id: String, _ load: Int?) -> Server {
        Server(id: id, name: id, region: "eu", country: "GB", load: load)
    }

    // Lands on element `index` of whichever pool the pick settles on.
    private func roll(_ index: Int, of size: Int) -> () -> Double {
        { Double(index) / Double(size) }
    }

    func testNothingToPickFromGivesNil() {
        XCTAssertNil(ServerPick.random(from: []))
    }

    func testTheOnlyServerIsPicked() {
        XCTAssertEqual(ServerPick.random(from: [node("a", 10)], roll: roll(0, of: 1))?.id, "a")
    }

    func testOnlyServersAtOrBelowTheThresholdArePicked() {
        let servers = [node("busy", 90), node("light", 10), node("alsoBusy", 99)]
        for step in 0..<10 {
            XCTAssertEqual(ServerPick.random(from: servers, roll: { Double(step) / 10 })?.id, "light")
        }
    }

    func testTheThresholdIsInclusive() {
        let servers = [node("busy", 76), node("edge", ServerPick.preferredMaxLoad)]
        XCTAssertEqual(ServerPick.random(from: servers, roll: { 0 })?.id, "edge")
    }

    func testEveryServerIsEligibleWhenAllAreCongestedOrUnreported() {
        for servers in [[node("a", 90), node("b", 99)], [node("a", nil), node("b", nil)]] {
            XCTAssertEqual(ServerPick.random(from: servers, roll: roll(0, of: 2))?.id, "a")
            XCTAssertEqual(ServerPick.random(from: servers, roll: roll(1, of: 2))?.id, "b")
        }
    }

    func testUnknownLoadIsNotTreatedAsLight() {
        let servers = [node("unknown", nil), node("light", 5)]
        for step in 0..<10 {
            XCTAssertEqual(ServerPick.random(from: servers, roll: { Double(step) / 10 })?.id, "light")
        }
    }

    func testThePickIsUniformAcrossTheEligiblePool() {
        let servers = [node("a", 10), node("busy", 80), node("b", 20), node("c", 30)]
        let picks = (0..<300).compactMap { step in ServerPick.random(from: servers, roll: { Double(step) / 300 })?.id }
        XCTAssertEqual(Dictionary(grouping: picks, by: { $0 }).mapValues(\.count), ["a": 100, "b": 100, "c": 100])
    }

    func testRollsAtOrPastTheTopStillPickAServer() {
        let servers = [node("a", 10), node("b", 20)]
        XCTAssertEqual(ServerPick.random(from: servers, roll: { 0.999_999_999 })?.id, "b")
        XCTAssertEqual(ServerPick.random(from: servers, roll: { 1 })?.id, "b")
        XCTAssertEqual(ServerPick.random(from: servers, roll: { .nan })?.id, "a")
    }

    private lazy var world = [
        Server(id: "lon-1", name: "London", region: "London", country: "GB", load: 20, lat: 51.5, lon: -0.1),
        Server(id: "lon-2", name: "London", region: "London", country: "GB", load: 90, lat: 51.5, lon: -0.1),
        Server(id: "nyc-1", name: "New York", region: "New York", country: "US", load: 10, lat: 40.7, lon: -74),
        Server(id: "ams-1", name: "Amsterdam", region: "Amsterdam", country: "NL", load: 40, lat: 52.4, lon: 4.9),
        Server(id: "sin-1", name: "Singapore", region: "Singapore", country: "SG", load: 5, lat: 1.4, lon: 103.8),
        Server(id: "syd-1", name: "Sydney", region: "Sydney", country: "AU", load: 5, lat: -33.9, lon: 151.2),
        Server(id: "gru-1", name: "São Paulo", region: "São Paulo", country: "BR", load: 5, lat: -23.5, lon: -46.6),
        node("lost-1", 5),
    ]

    private func everyPick(near place: DevicePlace?) -> Set<String> {
        Set((0..<100).compactMap { step in ServerPick.random(from: world, near: place, roll: { Double(step) / 100 })?.id })
    }

    func testThePickStaysAmongTheLightServersNearTheDevice() throws {
        let near: [(String, Set<String>)] = [
            ("Europe/Berlin", ["lon-1", "ams-1"]), ("Europe/Moscow", ["lon-1", "ams-1"]), ("Asia/Tehran", ["lon-1", "ams-1"]),
            ("America/Chicago", ["nyc-1"]), ("Asia/Shanghai", ["sin-1"]), ("Australia/Sydney", ["syd-1"]),
            ("America/Sao_Paulo", ["gru-1"]), ("America/Argentina/Buenos_Aires", ["gru-1"]), ("America/Santiago", ["gru-1"]),
            ("America/Bogota", ["nyc-1", "gru-1"]), ("Africa/Lagos", ["lon-1", "ams-1"]),
        ]
        for (zone, expected) in near {
            let place = DevicePlace(timeZone: try XCTUnwrap(TimeZone(identifier: zone)))
            XCTAssertNotNil(place, zone)
            XCTAssertEqual(everyPick(near: place), expected, zone)
        }
    }

    func testAnUnknownTimeZoneLeavesEveryLightServerEligible() throws {
        XCTAssertNil(DevicePlace(timeZone: try XCTUnwrap(TimeZone(identifier: "UTC"))))
        XCTAssertNil(DevicePlace(january: 15 * 3600, july: 15 * 3600))
        XCTAssertEqual(everyPick(near: nil), ["lon-1", "nyc-1", "ams-1", "sin-1", "syd-1", "gru-1", "lost-1"])
    }

    func testServersWithoutAPlaceAreAllEligible() {
        let servers = [node("a", 10), node("b", 20)]
        XCTAssertEqual(ServerPick.nearest(to: DevicePlace(january: 3600, july: 7200), in: servers), servers)
    }
}
