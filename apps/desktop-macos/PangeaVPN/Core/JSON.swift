import Foundation

/// Small readers over JSONSerialization's output ([String: Any], [Any],
/// NSNumber, String, NSNull). The presenter's tree and the host calls are
/// loosely typed JSON; these keep the reading explicit and forgiving.
enum JSON {
    static func parse(_ data: Data) -> Any? {
        if data.isEmpty {
            return nil
        }
        return try? JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed])
    }

    /// Serialises a JSON value. Top-level fragments (a bare string or bool)
    /// are allowed, as a host reply's result can be one.
    static func encode(_ value: Any?) -> Data? {
        let v = value ?? NSNull()
        if !JSONSerialization.isValidJSONObject(v) {
            // A fragment: wrap it, then strip the array brackets.
            guard let wrapped = try? JSONSerialization.data(withJSONObject: [v], options: []),
                  var s = String(data: wrapped, encoding: .utf8),
                  s.hasPrefix("["), s.hasSuffix("]") else {
                return nil
            }
            s.removeFirst()
            s.removeLast()
            return Data(s.utf8)
        }
        return try? JSONSerialization.data(withJSONObject: v, options: [])
    }

    static func encodeString(_ value: Any?) -> String? {
        guard let data = encode(value) else { return nil }
        return String(data: data, encoding: .utf8)
    }

    static func object(_ v: Any?) -> [String: Any]? { v as? [String: Any] }

    static func array(_ v: Any?) -> [Any] { (v as? [Any]) ?? [] }

    static func string(_ v: Any?) -> String? { v as? String }

    static func bool(_ v: Any?) -> Bool? {
        // A JSON true/false arrives as an NSNumber backed by CFBoolean.
        if let n = v as? NSNumber, CFGetTypeID(n) == CFBooleanGetTypeID() {
            return n.boolValue
        }
        return nil
    }

    static func double(_ v: Any?) -> Double? {
        if let n = v as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID() {
            return n.doubleValue
        }
        return nil
    }

    static func int(_ v: Any?) -> Int? {
        if let d = double(v) {
            return Int(d)
        }
        return nil
    }

    static func int64(_ v: Any?) -> Int64? {
        if let n = v as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID() {
            return n.int64Value
        }
        return nil
    }

    static func stringMap(_ v: Any?) -> [String: String] {
        guard let m = v as? [String: Any] else { return [:] }
        var out: [String: String] = [:]
        for (k, value) in m {
            if let s = value as? String {
                out[k] = s
            }
        }
        return out
    }
}
