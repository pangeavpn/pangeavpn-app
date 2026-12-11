import Foundation
import Observation

/// One element or text node of the presenter's tree (desktopcore/ui), as
/// dom.NodeJSON sends it. Text nodes have tag "#text".
final class UiNode {
    let nid: Int64
    let key: String
    let tag: String
    let text: String?
    let id: String?
    let classes: Set<String>
    /// Class names in document order (the set loses it).
    let classList: [String]
    let attrs: [String: String]
    let style: [String: String]
    let hidden: Bool
    let disabled: Bool
    let value: String?
    let checked: Bool?
    /// An <svg> element's inner markup; its children are not sent.
    let svg: String?
    let childNids: [Int64]

    weak var doc: UiDocument?

    init(json j: [String: Any]) {
        nid = JSON.int64(j["nid"]) ?? 0
        key = JSON.string(j["key"]) ?? ""
        tag = JSON.string(j["tag"]) ?? ""
        text = JSON.string(j["text"])
        let rawId = JSON.string(j["id"])
        id = (rawId?.isEmpty ?? true) ? nil : rawId
        var list: [String] = []
        for c in JSON.array(j["classes"]) {
            if let s = c as? String {
                list.append(s)
            }
        }
        classList = list
        classes = Set(list)
        attrs = JSON.stringMap(j["attrs"])
        style = JSON.stringMap(j["style"])
        hidden = JSON.bool(j["hidden"]) ?? false
        disabled = JSON.bool(j["disabled"]) ?? false
        value = JSON.string(j["value"])
        checked = JSON.bool(j["checked"])
        svg = JSON.string(j["svg"])
        var kids: [Int64] = []
        for c in JSON.array(j["children"]) {
            if let n = JSON.int64(c) {
                kids.append(n)
            }
        }
        childNids = kids
    }

    var isText: Bool { tag == "#text" }

    func has(_ cls: String) -> Bool { classes.contains(cls) }

    func attr(_ name: String) -> String? { attrs[name] }

    func css(_ prop: String) -> String? { style[prop] }

    var parent: UiNode? { doc?.parentOf(nid) }

    var children: [UiNode] {
        guard let doc else { return [] }
        var out: [UiNode] = []
        for n in childNids {
            if let c = doc.byNid(n) {
                out.append(c)
            }
        }
        return out
    }

    var elements: [UiNode] { children.filter { !$0.isText } }

    /// An <svg> element as standalone markup: its viewBox and inner markup.
    var svgMarkup: String? {
        guard let svg else { return nil }
        return "<svg viewBox=\"\(attr("viewBox") ?? "0 0 24 24")\">\(svg)</svg>"
    }

    /// Node.textContent: every descendant text node, in order.
    var textContent: String {
        if isText {
            return text ?? ""
        }
        var out = ""
        appendText(into: &out)
        return out
    }

    private func appendText(into out: inout String) {
        for c in children {
            if c.isText {
                out += c.text ?? ""
            } else {
                c.appendText(into: &out)
            }
        }
    }

    /// True when this node or an ancestor carries the hidden attribute, or
    /// an inline display:none (the loading screen is hidden that way).
    var hiddenInTree: Bool {
        var n: UiNode? = self
        while let cur = n {
            if cur.hidden || cur.css("display") == "none" {
                return true
            }
            n = cur.parent
        }
        return false
    }

    /// Shown: neither hidden itself nor display:none inline.
    var shown: Bool { !hidden && css("display") != "none" }

    /// The first descendant element matching the predicate, depth first.
    func find(_ match: (UiNode) -> Bool) -> UiNode? {
        for c in elements {
            if match(c) {
                return c
            }
            if let hit = c.find(match) {
                return hit
            }
        }
        return nil
    }

    /// querySelector(".cls") under this node.
    func findClass(_ cls: String) -> UiNode? { find { $0.has(cls) } }

    /// querySelector("tag") under this node.
    func findTag(_ tag: String) -> UiNode? { find { $0.tag == tag } }

    /// Every descendant element matching the predicate, in document order.
    func findAll(_ match: (UiNode) -> Bool) -> [UiNode] {
        var out: [UiNode] = []
        collect(match, into: &out)
        return out
    }

    private func collect(_ match: (UiNode) -> Bool, into out: inout [UiNode]) {
        for c in elements {
            if match(c) {
                out.append(c)
            }
            c.collect(match, into: &out)
        }
    }
}

/// A shell request from the presenter (dom.Request): focus, select, scroll, clipboard…
struct UiRequest {
    let kind: String
    let nid: Int64
    let key: String?
    let data: [String: Any]
}

/// What one patch changed, for views that refresh selectively.
struct UiChange {
    let nodes: [UiNode]
    let removed: [Int64]
    let requests: [UiRequest]
    /// A snapshot: the whole tree, taking the place of the one held.
    let replaced: Bool
}

/// The shell's copy of the presenter's element tree. Snapshots replace it;
/// patches carry changed nodes in full and the nids that left.
///
/// Observable: a view that reads the tree in its body redraws on every
/// patch. Views take the document as an input, and SwiftUI compares a
/// class input by identity, which never changes, so without this only the
/// root view redrew and the screens stayed as first drawn.
@Observable
final class UiDocument {
    private var nodes: [Int64: UiNode] = [:]
    private var parents: [Int64: Int64] = [:]
    private var ids: [String: Int64] = [:]

    private(set) var rev: Int64 = 0
    private(set) var rootNid: Int64 = 0

    var root: UiNode? { byNid(rootNid) }

    func byNid(_ nid: Int64) -> UiNode? { nodes[nid] }

    /// document.getElementById.
    subscript(id: String) -> UiNode? {
        guard let nid = ids[id] else { return nil }
        return nodes[nid]
    }

    func parentOf(_ nid: Int64) -> UiNode? {
        guard let p = parents[nid] else { return nil }
        return nodes[p]
    }

    /// The <html> element: theme, accent, lang, dir, region style.
    var html: UiNode? {
        guard let r = root else { return nil }
        if r.tag == "html" {
            return r
        }
        return r.elements.first { $0.tag == "html" }
    }

    /// The <body> element, which carries the state and theme attributes.
    var body: UiNode? { html?.elements.first { $0.tag == "body" } }

    var count: Int { nodes.count }

    @discardableResult
    func apply(_ patch: [String: Any], replace: Bool) -> UiChange {
        if replace {
            nodes.removeAll()
            parents.removeAll()
            ids.removeAll()
        }
        if let r = JSON.int64(patch["rev"]) {
            rev = r
        }
        if let r = JSON.int64(patch["root"]) {
            rootNid = r
        }
        var removed: [Int64] = []
        for r in JSON.array(patch["removed"]) {
            guard let nid = JSON.int64(r) else { continue }
            if let old = nodes.removeValue(forKey: nid), let oldId = old.id, ids[oldId] == nid {
                ids.removeValue(forKey: oldId)
            }
            parents.removeValue(forKey: nid)
            removed.append(nid)
        }
        var changed: [UiNode] = []
        for raw in JSON.array(patch["nodes"]) {
            guard let j = raw as? [String: Any] else { continue }
            let n = UiNode(json: j)
            n.doc = self
            if let old = nodes[n.nid], let oldId = old.id, oldId != n.id, ids[oldId] == n.nid {
                ids.removeValue(forKey: oldId)
            }
            nodes[n.nid] = n
            if let id = n.id {
                ids[id] = n.nid
            }
            for c in n.childNids {
                parents[c] = n.nid
            }
            changed.append(n)
        }
        var requests: [UiRequest] = []
        for raw in JSON.array(patch["requests"]) {
            guard let r = raw as? [String: Any] else { continue }
            requests.append(UiRequest(
                kind: JSON.string(r["kind"]) ?? "",
                nid: JSON.int64(r["nid"]) ?? 0,
                key: JSON.string(r["key"]),
                data: JSON.object(r["data"]) ?? [:]
            ))
        }
        return UiChange(nodes: changed, removed: removed, requests: requests, replaced: replace)
    }
}
