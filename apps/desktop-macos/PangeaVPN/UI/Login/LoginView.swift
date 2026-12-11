import AppKit
import SwiftUI

/// #loginScreen: the aside (glow, dot grid, breathing map, wordmark) and
/// the 352px sign-in column (the chooser, or the browser sign-in panel).
struct LoginView: View {
    let doc: UiDocument
    let screen: UiNode
    @Environment(\.look) private var look

    var body: some View {
        HStack(spacing: 0) {
            LoginAside(screen: screen)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            LoginContent(doc: doc)
                .frame(width: 352)
                .frame(maxHeight: .infinity)
        }
        .background(look.p.bgBase.color)
        .overlay(alignment: .topTrailing) {
            HStack(spacing: 4) {
                if let theme = doc["loginThemeToggleBtn"], theme.shown {
                    ThemeToggle(node: theme)
                }
                if let settings = doc["loginSettingsBtn"], settings.shown {
                    NodeButton(settings) { hover in
                        IconButtonChrome(hover: hover) { color in
                            NodeIcon(node: settings, size: 17, color: color)
                        }
                    }
                }
            }
            .padding(.top, 12)
            .padding(.trailing, 12)
        }
    }
}

/// .login-aside: two radial gradients over the base, the bottom fade, the
/// map and the wordmark.
struct LoginAside: View {
    /// #loginScreen, for what its wordmark is to a screen reader.
    var screen: UiNode? = nil
    @Environment(\.look) private var look

    var body: some View {
        GeometryReader { geo in
            let w = geo.size.width
            let h = geo.size.height
            // circle at 42% 46%, farthest-corner, fading out by 62%.
            let cx = w * 0.42
            let cy = h * 0.46
            let farthest = sqrt(pow(max(cx, w - cx), 2) + pow(max(cy, h - cy), 2))
            ZStack(alignment: .topLeading) {
                look.p.bgBase.color
                // The 16px dot grid: one dot per tile, centred, r ~1.2px.
                Canvas { ctx, size in
                    let dot = look.accent.alpha(0.16).color
                    var y: CGFloat = 8
                    while y < size.height + 8 {
                        var x: CGFloat = 8
                        while x < size.width + 8 {
                            ctx.fill(Path(ellipseIn: CGRect(x: x - 1.2, y: y - 1.2, width: 2.4, height: 2.4)), with: .color(dot))
                            x += 16
                        }
                        y += 16
                    }
                }
                RadialGradient(colors: [look.accent.alpha(0.22).color, look.accent.alpha(0).color],
                               center: UnitPoint(x: 0.42, y: 0.46), startRadius: 0, endRadius: farthest * 0.62)
                // ::after: the base colour rising from the bottom.
                LinearGradient(stops: [
                    .init(color: look.p.bgBase.color, location: 0.04),
                    .init(color: look.p.bgBase.alpha(0).color, location: 0.42),
                ], startPoint: .bottom, endPoint: .top)
                DriftMapView(state: "DISCONNECTED", login: true)
                    .frame(width: 300, height: 300)
                    .shadow(color: look.light ? .clear : look.accent.alpha(0.35).color, radius: 9)
                    // top 50%, start 50%, translate(-50%, -60%).
                    .position(x: look.rtl ? w - w / 2 : w / 2, y: h / 2 - 30)
                HStack(spacing: 10) {
                    BrandLogo(size: 26, color: look.accent.color)
                        // .login-brand, role="img".
                        .domNamed(screen?.findClass("login-brand"))
                    // 1.45rem at weight 650, which Helvetica answers with
                    // Bold; a normal line (26px), the baseline where Blink
                    // puts Helvetica's.
                    CSSText("PangeaVPN", Fonts.displayNS(23.2, weight: 700), look.p.textPrimary.color, tracking: -0.03 * 23.2)
                        .fixedSize()
                        .domText(screen?.findClass("login-wordmark")?.findTag("h1"))
                }
                .padding(.leading, 28)
                .padding(.bottom, 26)
                .frame(width: w, height: h, alignment: .bottomLeading)
            }
            .frame(width: w, height: h)
            .clipped()
        }
    }
}

/// .login-content: padding 40px 32px 20px, centred, gap 10px, on the
/// surface with a hairline and a soft shadow on its inner edge. The
/// hairline is a border: it takes its pixel before the padding.
struct LoginContent: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        VStack(spacing: 10) {
            Spacer(minLength: 0)
            if let chooser = doc["loginChooser"], chooser.shown {
                LoginChooser(doc: doc)
            }
            if let panel = doc["browserSignInPanel"], panel.shown {
                BrowserSignInPanel(doc: doc)
            }
            CSSText(doc["loginScreenMessage"]?.textContent ?? "", Fonts.bodyNS(13.6), p.textMuted.color, lines: nil, align: .center)
                // min-height: 20px, the text at its top.
                .frame(minHeight: 20, alignment: .top)
            Spacer(minLength: 0)
        }
        .padding(EdgeInsets(top: 40, leading: 33, bottom: 20, trailing: 32))
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(p.bgSurface.color)
        .overlay(alignment: .leading) {
            Rectangle().fill(p.border.color).frame(width: 1)
        }
        .background(alignment: .leading) {
            // box-shadow: -24px 0 48px rgba(0,0,0,.18) (lighter on cream).
            Rectangle()
                .fill(p.bgSurface.color)
                .shadow(color: look.light ? RGBA(30.0 / 255, 28.0 / 255, 28.0 / 255, 0.05).color : RGBA(0, 0, 0, 0.18).color,
                        radius: look.light ? 16 : 24, x: look.light ? -12 : -24, y: 0)
        }
    }
}

/// .login-chooser: browser sign-in, its note, "or", the account-number
/// subtitle and link, the token field, the cached token, Sign In.
struct LoginChooser: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        VStack(spacing: 12) {
            if let browser = doc["browserSignInBtn"], browser.shown {
                LoginButton(node: browser, ghost: false)
            }
            if let note = doc["loginChooser"]?.elements.first(where: { $0.has("login-note") }), note.shown {
                LoginNote(text: note.textContent)
            }
            if let or = doc["loginChooser"]?.findClass("login-or") {
                LoginOr(text: or.textContent)
                    // .login-or is aria-hidden: a rule between two ways in.
                    .domLayerAway(or.ariaHidden)
            }
            if let subtitle = doc["loginChooser"]?.findClass("login-subtitle") {
                LoginSubtitle(node: subtitle)
            }
            if let input = doc["loginTokenInput"], input.shown {
                TokenField(node: input)
            }
            if let cached = doc["cachedTokenBtn"], cached.shown {
                NodeButton(cached) { hover in
                    CSSText(cached.textContent, NSFont.monospacedSystemFont(ofSize: 12.8, weight: .regular),
                            (hover ? p.textPrimary : p.textSecondary).color, lines: nil, align: .center)
                        .padding(.vertical, 8)
                        .padding(.horizontal, 12)
                        .background(RoundedRectangle(cornerRadius: 8).fill((hover ? p.border : p.bgSurface).color))
                        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder((hover ? look.accent : p.border).color, lineWidth: 1))
                }
                .padding(.top, 8)
            }
            if let signIn = doc["loginScreenBtn"], signIn.shown {
                LoginButton(node: signIn, ghost: true)
            }
        }
        .frame(maxWidth: .infinity)
    }
}

/// #browserSignInPanel: status, the pair code, the code form, the actions.
struct BrowserSignInPanel: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        VStack(spacing: 12) {
            if let status = doc["browserSignInStatus"] {
                // #browserSignInStatus over .login-subtitle: 1rem semibold
                // in the primary colour, the subtitle's line-height.
                CSSText(status.textContent, Fonts.bodyNS(16, .semibold), p.textPrimary.color, lineHeight: cssLineHeight(16, 1.45), lines: nil, align: .center)
            }
            if let note = doc["browserSignInPanel"]?.elements.first(where: { $0.has("login-note") }), note.shown {
                LoginNote(text: note.textContent)
            }
            if let pair = doc["browserSignInPairCode"], !pair.textContent.isEmpty {
                // .browser-signin-pair: 1.6rem mono 600, tracked .12em, a dashed accent frame.
                // 10px 22px inside the 1px border.
                CSSText(pair.textContent, Fonts.monoNS(25.6, .semibold), p.textPrimary.color, tracking: 25.6 * 0.12)
                    .padding(.vertical, 11)
                    .padding(.horizontal, 23)
                    .background(RoundedRectangle(cornerRadius: 12).fill(p.fieldBg.color))
                    .overlay(RoundedRectangle(cornerRadius: 12)
                        .strokeBorder(look.accent.alpha(0.6).color, style: StrokeStyle(lineWidth: 1, dash: [3, 3])))
                    .background(RoundedRectangle(cornerRadius: 16).fill(look.accentGlow.color).padding(-4))
            }
            if let form = doc["browserSignInCodeForm"], form.shown {
                VStack(spacing: 10) {
                    if let input = doc["browserSignInCodeInput"] {
                        TokenField(node: input)
                    }
                    if let btn = doc["browserSignInCodeBtn"], btn.shown {
                        LoginButton(node: btn, ghost: false)
                    }
                }
            }
            HStack(spacing: 8) {
                ForEach(["browserSignInEnterCodeBtn", "browserSignInCancelBtn"], id: \.self) { id in
                    if let b = doc[id], b.shown {
                        NodeButton(b) { hover in
                            CSSText(b.textContent, Fonts.bodyNS(13.6, .medium), p.btnGhostText.color, align: .center)
                                .padding(.vertical, 8)
                                .padding(.horizontal, 16)
                                .background(Capsule().fill((hover ? p.btnGhostHover : p.btnGhostBg).color))
                                .cssTransition(hover)
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity)
    }
}

/// #loginScreen .login-button: full width, 12px radius; the accent one
/// carries a sheen, a top highlight and a glow; the ghost one a border.
struct LoginButton: View {
    let node: UiNode
    let ghost: Bool
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        NodeButton(node) { hover in
            let shape = RoundedRectangle(cornerRadius: 12)
            // line-height: normal, rounded as Chromium does; the ghost's 1px
            // border takes room a strokeBorder does not.
            let font = Fonts.bodyNS(15.2, .semibold)
            let label = CSSText(node.textContent, font,
                                ghost ? p.btnGhostText.color : look.accentText.color,
                                lineHeight: cssNormalLineHeight(font), align: .center)
                .frame(maxWidth: .infinity)
                .padding(.vertical, ghost ? 13 : 12)
                .padding(.horizontal, ghost ? 17 : 16)
            if ghost {
                label
                    .background(shape.fill((hover ? p.btnGhostHover : p.btnGhostBg).color))
                    .overlay(shape.strokeBorder(p.border.color, lineWidth: 1))
                    .opacity(node.disabled ? 0.5 : 1)
                    .cssTransition(hover)
            } else {
                label
                    .background(
                        ZStack {
                            // box-shadow: 0 6px 20px -6px (0 10px 26px -6px
                            // hovered): the shape 6px in, blurred by half
                            // the CSS radius (shadow's radius is the sigma,
                            // as measured), behind the button.
                            RoundedRectangle(cornerRadius: 6)
                                .fill(look.accent.color)
                                .padding(6)
                                .shadow(color: look.accent.alpha(hover ? 0.85 : 0.7).color, radius: hover ? 13 : 10, x: 0, y: hover ? 10 : 6)
                            shape.fill((hover ? look.accentHover : look.accent).color)
                            shape.fill(LinearGradient(stops: [
                                .init(color: RGBA(1, 1, 1, 0.12).color, location: 0),
                                .init(color: RGBA(1, 1, 1, 0).color, location: 0.6),
                            ], startPoint: .top, endPoint: .bottom))
                        }
                    )
                    .overlay(alignment: .top) {
                        // inset 0 1px 0 rgb(255 255 255 / .18)
                        shape.strokeBorder(RGBA(1, 1, 1, 0.18).color, lineWidth: 1)
                            .mask(Rectangle().frame(height: 1).frame(maxHeight: .infinity, alignment: .top))
                    }
                    .offset(y: hover && !node.disabled ? -1 : 0)
                    .opacity(node.disabled ? 0.5 : 1)
                    .cssTransition(hover)
            }
        }
    }
}

/// .login-token-input: 42px, mono, centred, the field colours; focus turns
/// the border accent with a 3px glow ring.
struct TokenField: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        DomTextField(node: node, font: Fonts.monoNS(13.76), color: p.textPrimary.color,
                     placeholderColor: RGBA(hex: 0x757575).color, alignment: .center, tracking: 13.76 * 0.02)
            // 42px: a normal mono line, 12px 10px padding and the border,
            // which strokeBorder leaves out.
            .frame(height: cssNormalLineHeight(Fonts.monoNS(13.76)))
            .padding(.vertical, 13)
            .padding(.horizontal, 11)
            .background(RoundedRectangle(cornerRadius: 12).fill(p.fieldBg.color))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(p.fieldBorder.color, lineWidth: 1))
            .opacity(node.disabled ? 0.5 : 1)
            .padding(.top, 2)
    }
}

/// .login-note: 0.75rem muted, line-height 1.45, centred.
struct LoginNote: View {
    let text: String
    @Environment(\.look) private var look

    var body: some View {
        CSSText(text, Fonts.bodyNS(12), look.p.textMuted.color, lineHeight: cssLineHeight(12, 1.45), lines: nil, align: .center)
    }
}

/// .login-or: hairlines either side of a tracked, uppercase "or".
struct LoginOr: View {
    let text: String
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        HStack(spacing: 12) {
            Rectangle().fill(p.border.color).frame(height: 1)
            CSSText(text, Fonts.bodyNS(11.2), p.textMuted.color, tracking: 11.2 * 0.14, uppercase: true)
                .fixedSize()
            Rectangle().fill(p.border.color).frame(height: 1)
        }
        .padding(.vertical, 4)
    }
}

/// .login-subtitle: the prompt, then the dashboard link in the accent, in
/// one paragraph: the link wraps along with the prompt's words, as inline
/// text does, rather than taking a line of its own.
struct LoginSubtitle: View {
    let node: UiNode
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session

    /// The link's run points here; opening it clicks the <a>.
    private static let linkURL = URL(string: "pangea-dom://login-link")!

    var body: some View {
        let p = look.p
        let nsFont = Fonts.bodyNS(13.12)
        let font = Font(nsFont as CTFont)
        // line-height 1.45 over the line Text sets, the floored half of the
        // extra above and the rest below, as Blink's half-leading. Text with
        // a link run sets each line a pixel taller than plain Text does
        // (20px strides for 19.02, as measured in CI): the spacing gives it
        // back.
        let extra = max(0, 13.12 * 1.45 - cssNormalLineHeight(nsFont))
        let above = (extra / 2).rounded(.down)
        let link = node.findTag("a")
        var text = AttributedString(node.findTag("span")?.textContent ?? "")
        text.foregroundColor = p.textSecondary.color
        if let link {
            var run = AttributedString(link.textContent)
            run.link = Self.linkURL
            run.foregroundColor = look.accent.color
            text += AttributedString(" ") + run
        }
        return Text(text)
            .font(font)
            .multilineTextAlignment(.center)
            .lineSpacing(max(0, extra - 1))
            .padding(.top, above)
            .padding(.bottom, extra - above)
            .domInLayer()
            .environment(\.openURL, OpenURLAction { url in
                if url == Self.linkURL, let link {
                    session.click(link)
                }
                return .handled
            })
    }
}
