import Foundation

// A connect with nothing picked goes to a random light node near the device, so new users never herd onto one server.
enum ServerPick {
    static let preferredMaxLoad = 75

    // How much farther than the closest node another may be and still count as near.
    static let nearKm = 2000.0

    static func random(from servers: [Server], near place: DevicePlace? = nil, roll: () -> Double = { Double.random(in: 0..<1) }) -> Server? {
        guard !servers.isEmpty else { return nil }
        let light = servers.filter { ($0.load ?? Int.max) <= preferredMaxLoad }
        let pool = nearest(to: place, in: light.isEmpty ? servers : light)
        let value = roll()
        let scaled = value.isFinite ? (value * Double(pool.count)).rounded(.down) : 0
        // A roll of exactly 1 would index one past the end.
        return pool[Int(max(0, min(scaled, Double(pool.count - 1))))]
    }

    // Every node when the device or none of the nodes can be placed.
    static func nearest(to place: DevicePlace?, in servers: [Server]) -> [Server] {
        guard let place else { return servers }
        let away = servers.map { server -> Double in
            guard let lat = server.lat, let lon = server.lon else { return .infinity }
            return place.distanceKm(toLat: lat, lon: lon)
        }
        guard let closest = away.min(), closest.isFinite else { return servers }
        return zip(servers, away).filter { $0.1 <= closest + nearKm }.map { $0.0 }
    }
}

// Where the device's own clock says it is, as in the core's geo package: 15 degrees of longitude an hour from UTC,
// and south of the equator when summer is in January. Without summer time, UTC-5 to UTC+2 is South America, the
// Caribbean and Africa, on both sides of the equator. Nil for a zone that is unknown or never leaves UTC.
struct DevicePlace: Equatable {
    // On this meridian, anywhere from south to north.
    let south: Double
    let north: Double
    let lon: Double

    init?(january: Int, july: Int) {
        let standard = min(january, july)
        guard january != 0 || july != 0, standard >= -12 * 3600, standard <= 14 * 3600 else { return nil }
        if january > july {
            south = -30
            north = -30
        } else if january == july, standard >= -5 * 3600, standard <= 2 * 3600 {
            south = -35
            north = 20
        } else {
            south = 40
            north = 40
        }
        lon = Double(standard) / 3600 * 15
    }

    init?(timeZone: TimeZone, now: Date = Date()) {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        let year = calendar.component(.year, from: now)
        guard let january = calendar.date(from: DateComponents(year: year, month: 1, day: 1, hour: 12)),
              let july = calendar.date(from: DateComponents(year: year, month: 7, day: 1, hour: 12)) else { return nil }
        self.init(january: timeZone.secondsFromGMT(for: january), july: timeZone.secondsFromGMT(for: july))
    }

    // From the closest place the device may be in.
    func distanceKm(toLat otherLat: Double, lon otherLon: Double) -> Double {
        let rad = Double.pi / 180
        // Where the great circle from there meets the meridian squarely.
        let square = atan2(sin(otherLat * rad), cos(otherLat * rad) * cos((otherLon - lon) * rad)) / rad
        let lat = min(max(square, south), north)
        let sinLat = sin((otherLat - lat) * rad / 2)
        let sinLon = sin((otherLon - lon) * rad / 2)
        let h = sinLat * sinLat + cos(lat * rad) * cos(otherLat * rad) * sinLon * sinLon
        return 2 * 6371 * asin(min(1, h.squareRoot()))
    }
}
