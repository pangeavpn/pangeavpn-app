//go:build linux

package gtkui

import (
	"html"
	"math"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/mapdraw"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/stylesheet"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

// loginView is #loginScreen: the continent aside (1fr) and the 352px
// sign-in column, with the theme and settings buttons over the top end.
type loginView struct {
	s    *Shell
	root *gtk.Overlay

	aside   *gtk.DrawingArea
	painter *mapdraw.Painter
	brand   *gtk.Label

	themeToggle *gtk.Button
	themeGlyph  *gtk.Label
	settings    *gtk.Button
	settingsIco *icon

	chooser     *gtk.Box
	browser     *gtk.Button
	browserLbl  *gtk.Label
	note        *gtk.Label
	or          *gtk.Label
	subtitle    *gtk.Label
	token       *field
	cached      *gtk.Button
	cachedLbl   *gtk.Label
	signIn      *gtk.Button
	signInLabel *gtk.Label

	panel     *gtk.Box
	status    *gtk.Label
	panelNote *gtk.Label
	pair      *gtk.Label
	codeForm  *gtk.Box
	code      *field
	codeBtn   *gtk.Button
	codeLbl   *gtk.Label
	enterCode *gtk.Button
	enterLbl  *gtk.Label
	cancel    *gtk.Button
	cancelLbl *gtk.Label
	message   *gtk.Label
}

func newLoginView(s *Shell) *loginView {
	v := &loginView{s: s}
	v.root = gtk.NewOverlay()
	v.root.AddCSSClass("login-screen")
	v.root.SetName("LoginScreen")
	v.root.SetVisible(false)

	cols := box(false, 0)
	// .login-aside: the glow, the dot grid, the map and the fade.
	asideWrap := named(gtk.NewOverlay(), "LoginAside")
	asideWrap.SetHExpand(true)
	v.aside = gtk.NewDrawingArea()
	v.aside.SetHExpand(true)
	v.aside.SetVExpand(true)
	setDraw(v.aside, v.drawAside)
	asideWrap.SetChild(v.aside)
	word := named(box(false, 10, "login-wordmark"), "LoginWordmark")
	word.SetHAlign(gtk.AlignStart)
	word.SetVAlign(gtk.AlignEnd)
	word.SetMarginStart(28)
	word.SetMarginBottom(26)
	word.Append(named(brandLogo(26), "LoginBrand"))
	v.brand = named(label("", "login-wordmark-title"), "LoginWordmarkTitle")
	v.brand.SetVAlign(gtk.AlignCenter)
	word.Append(v.brand)
	asideWrap.AddOverlay(word)
	cols.Append(asideWrap)

	// .login-content: padding 40 32 20, a centred column, gap 10.
	content := named(box(true, 0, "login-content"), "LoginContent")
	content.SetSizeRequest(352, -1)
	// grid-template-columns: 1fr 352px. Its wrapping paragraphs expand,
	// and GTK would pass that up and split the width with the aside.
	content.SetHExpand(false)
	inner := box(true, 10)
	inner.SetVExpand(true)
	inner.SetVAlign(gtk.AlignCenter)
	content.Append(inner)
	cols.Append(content)
	v.root.SetChild(cols)

	v.chooser = named(box(true, 12, "login-chooser"), "LoginChooser")
	v.browserLbl = gtk.NewLabel("")
	v.browser = named(button(v.browserLbl, "login-button"), "BrowserSignInBtn")
	s.wireClick(v.browser, "browserSignInBtn")
	v.chooser.Append(v.browser)
	v.note = named(centred(label("", "login-note")), "LoginNote")
	v.chooser.Append(v.note)
	orRow := named(box(false, 12, "login-or"), "LoginOr")
	for i := 0; i < 3; i++ {
		if i == 1 {
			v.or = named(gtk.NewLabel(""), "LoginOrText")
			v.or.AddCSSClass("login-or-text")
			orRow.Append(v.or)
			continue
		}
		line := box(false, 0, "login-or-line")
		line.SetHExpand(true)
		line.SetVAlign(gtk.AlignCenter)
		orRow.Append(line)
	}
	v.chooser.Append(orRow)
	v.subtitle = named(centred(label("", "login-subtitle")), "LoginSubtitle")
	// The dashboard link: a click goes to the presenter, which opens it.
	v.subtitle.ConnectActivateLink(func(uri string) bool {
		s.sess.ClickID("loginDashboardLink")
		return true
	})
	v.chooser.Append(v.subtitle)
	v.token = s.newField("loginTokenInput", "login-token-input")
	v.token.e.SetAlignment(0.5)
	v.token.e.SetName("LoginTokenInput")
	v.chooser.Append(v.token.e)
	v.cachedLbl = gtk.NewLabel("")
	v.cached = button(v.cachedLbl, "cached-token-btn")
	v.cached.SetVisible(false)
	s.wireClick(v.cached, "cachedTokenBtn")
	v.chooser.Append(v.cached)
	v.signInLabel = gtk.NewLabel("")
	v.signIn = named(button(v.signInLabel, "login-button", "btn-ghost"), "LoginScreenBtn")
	s.wireClick(v.signIn, "loginScreenBtn")
	v.chooser.Append(v.signIn)
	inner.Append(v.chooser)

	v.panel = named(box(true, 12, "browser-signin"), "BrowserSignInPanel")
	v.panel.SetVisible(false)
	v.status = named(centred(label("", "login-subtitle", "browser-signin-status")), "BrowserSignInStatus")
	v.panel.Append(v.status)
	v.panelNote = named(centred(label("", "login-note")), "BrowserSignInPairLabel")
	v.panel.Append(v.panelNote)
	v.pair = named(label("", "browser-signin-pair"), "BrowserSignInPairBox")
	v.pair.SetHAlign(gtk.AlignCenter)
	v.pair.SetSelectable(true)
	v.panel.Append(v.pair)
	v.codeForm = box(true, 10, "browser-signin-code")
	v.code = s.newField("browserSignInCodeInput", "login-token-input")
	v.code.e.SetAlignment(0.5)
	v.codeForm.Append(v.code.e)
	v.codeLbl = gtk.NewLabel("")
	v.codeBtn = button(v.codeLbl, "login-button")
	s.wireClick(v.codeBtn, "browserSignInCodeBtn")
	v.codeForm.Append(v.codeBtn)
	v.panel.Append(v.codeForm)
	acts := box(false, 8, "browser-signin-actions")
	acts.SetHAlign(gtk.AlignCenter)
	v.enterLbl = gtk.NewLabel("")
	v.enterCode = named(button(v.enterLbl, "btn-ghost", "browser-signin-action"), "BrowserSignInEnterCodeBtn")
	s.wireClick(v.enterCode, "browserSignInEnterCodeBtn")
	acts.Append(v.enterCode)
	v.cancelLbl = gtk.NewLabel("")
	v.cancel = named(button(v.cancelLbl, "btn-ghost", "browser-signin-action"), "BrowserSignInCancelBtn")
	s.wireClick(v.cancel, "browserSignInCancelBtn")
	acts.Append(v.cancel)
	v.panel.Append(acts)
	inner.Append(v.panel)

	v.message = named(centred(label("", "login-message")), "LoginScreenMessage")
	inner.Append(v.message)

	// .login-tools: top 12, end 12, gap 4.
	tools := box(false, 4, "login-tools")
	tools.SetHAlign(gtk.AlignEnd)
	tools.SetVAlign(gtk.AlignStart)
	tools.SetMarginTop(12)
	tools.SetMarginEnd(12)
	v.themeGlyph = gtk.NewLabel("")
	v.themeToggle = named(button(v.themeGlyph, "btn-icon", "theme-toggle"), "LoginThemeToggleBtn")
	s.wireClick(v.themeToggle, "loginThemeToggleBtn")
	tools.Append(v.themeToggle)
	v.settingsIco = newIcon(17, 17)
	v.settings = named(button(v.settingsIco, "btn-icon"), "LoginSettingsBtn")
	s.wireClick(v.settings, "loginSettingsBtn")
	tools.Append(v.settings)
	v.root.AddOverlay(tools)
	s.acc.bindLogin(v, word, orRow)
	return v
}

// centred is a wrapping, centred paragraph.
func centred(l *gtk.Label) *gtk.Label {
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	l.SetJustify(gtk.JustifyCenter)
	l.SetXAlign(0.5)
	// A paragraph wraps at its column's width, not at its longest word.
	l.SetMaxWidthChars(1)
	l.SetHExpand(true)
	return l
}

func (v *loginView) update(d *uitree.Document) {
	l := views.LoginOf(d)
	v.root.SetVisible(l.Shown)
	if !l.Shown {
		return
	}
	setText(v.brand, l.Brand)
	applyButton(v.themeToggle, l.ThemeToggle)
	setText(v.themeGlyph, l.ThemeToggle.Label)
	applyButton(v.settings, l.Settings)
	v.settingsIco.set(iconOf(d.Get("loginSettingsBtn")))

	v.chooser.SetVisible(l.Chooser)
	applyButton(v.browser, l.Browser)
	setText(v.browserLbl, l.Browser.Label)
	setText(v.note, l.Note)
	setText(v.or, l.Or)
	link := ""
	if l.Link != "" {
		link = ` <a href="` + html.EscapeString(l.LinkHref) + `">` + html.EscapeString(l.Link) + `</a>`
	}
	if markup := html.EscapeString(l.Subtitle) + link; v.subtitle.Label() != markup || !v.subtitle.UseMarkup() {
		v.subtitle.SetMarkup(markup)
		// The label makes its links anew from the markup.
		nameLink(v.subtitle, l.Link)
	}
	v.token.apply(l.Token)
	applyButton(v.cached, l.CachedToken)
	setText(v.cachedLbl, l.CachedToken.Label)
	applyButton(v.signIn, l.SignIn)
	setText(v.signInLabel, l.SignIn.Label)

	v.panel.SetVisible(l.BrowserPanel)
	setText(v.status, l.BrowserStatus)
	setText(v.panelNote, l.BrowserNote)
	setText(v.pair, l.PairCode)
	v.pair.SetVisible(l.PairCode != "")
	v.codeForm.SetVisible(l.CodeForm)
	v.code.apply(l.Code)
	applyButton(v.codeBtn, l.CodeSignIn)
	setText(v.codeLbl, l.CodeSignIn.Label)
	applyButton(v.enterCode, l.EnterCode)
	setText(v.enterLbl, l.EnterCode.Label)
	applyButton(v.cancel, l.Cancel)
	setText(v.cancelLbl, l.Cancel.Label)
	setText(v.message, l.Message)
}

// drawAside paints .login-aside: the base colour, a 16px dot grid, the
// glow at 42% 46%, the map (300px, centred, raised 10%) and the fade to
// the base colour at the foot.
func (v *loginView) drawAside(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	fw, fh := float64(w), float64(h)
	bg, accent := token("bg_base"), token("accent")
	cr.SetSourceRGBA(bg.R, bg.G, bg.B, 1)
	cr.Paint()

	// radial-gradient(circle, accent/0.16 1px, transparent 1.4px) 0 0 / 16px
	// 16px: a dot in each tile's centre, about 1.2px across the fade.
	cr.SetSourceRGBA(accent.R, accent.G, accent.B, 0.16)
	for y := 8.0; y < fh; y += 16 {
		for x := 8.0; x < fw; x += 16 {
			cr.NewSubPath()
			cr.Arc(x, y, 1.2, 0, 2*math.Pi)
		}
	}
	cr.Fill()

	// radial-gradient(circle at 42% 46%, accent/0.22, transparent 62%):
	// a circle out to the farthest corner.
	cx, cy := fw*0.42, fh*0.46
	r := math.Hypot(math.Max(cx, fw-cx), math.Max(cy, fh-cy))
	if p, err := cairo.NewPatternRadial(cx, cy, 0, cx, cy, r); err == nil {
		p.AddColorStopRGBA(0, accent.R, accent.G, accent.B, 0.22)
		p.AddColorStopRGBA(0.62, accent.R, accent.G, accent.B, 0)
		cr.SetSource(p)
		cr.Paint()
		closePattern(p)
	}

	if v.painter != nil {
		// translate(-50%, -60%) from the centre; mirrored in RTL, the same box.
		x, y := fw/2-150, fh/2-180
		if v.s.theme.Light {
			v.painter.Draw(canvas{cr}, x, y, 300, time.Now())
		} else {
			v.drawGlowingMap(cr, x, y, accent)
		}
	}

	// ::after: linear-gradient(to top, bg 4%, transparent 42%). Same
	// colour at both stops, so GTK's and CSS's interpolation agree.
	if p, err := cairo.NewPatternLinear(0, fh, 0, 0); err == nil {
		p.AddColorStopRGBA(0.04, bg.R, bg.G, bg.B, 1)
		p.AddColorStopRGBA(0.42, bg.R, bg.G, bg.B, 0)
		cr.SetSource(p)
		cr.Paint()
		closePattern(p)
	}
}

// drawGlowingMap is the dark theme's .drift-map with filter:
// drop-shadow(0 0 18px accent / 0.35): the map drawn offscreen with room
// for the blur, its alpha blurred and tinted under it.
func (v *loginView) drawGlowingMap(cr *cairo.Context, x, y float64, accent stylesheet.RGBA) {
	sigma := mapdraw.BlurSigma(18)
	pad := int(math.Ceil(3 * sigma))
	size := 300 + 2*pad
	img := cairo.CreateImageSurface(cairo.FormatARGB32, size, size)
	defer closeSurface(img)
	on := cairo.Create(img)
	v.painter.Draw(canvas{on}, float64(pad), float64(pad), 300, time.Now())
	closeContext(on)
	img.Flush()
	glow := cairo.CreateImageSurface(cairo.FormatARGB32, size, size)
	defer closeSurface(glow)
	glow.Flush()
	mapdraw.DropShadow(glow.Data(), img.Data(), size, size, img.Stride(), sigma,
		mapdraw.RGBA{R: accent.R, G: accent.G, B: accent.B, A: 0.35})
	glow.MarkDirty()
	cr.SetSourceSurface(glow, x-float64(pad), y-float64(pad))
	cr.Paint()
	cr.SetSourceSurface(img, x-float64(pad), y-float64(pad))
	cr.Paint()
}
