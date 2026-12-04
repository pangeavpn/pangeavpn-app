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
	v.root.SetVisible(false)

	cols := box(false, 0)
	// .login-aside: the glow, the dot grid, the map and the fade.
	asideWrap := gtk.NewOverlay()
	asideWrap.SetHExpand(true)
	v.aside = gtk.NewDrawingArea()
	v.aside.SetHExpand(true)
	v.aside.SetVExpand(true)
	v.aside.SetDrawFunc(v.drawAside)
	asideWrap.SetChild(v.aside)
	word := box(false, 10, "login-wordmark")
	word.SetHAlign(gtk.AlignStart)
	word.SetVAlign(gtk.AlignEnd)
	word.SetMarginStart(28)
	word.SetMarginBottom(26)
	word.Append(brandLogo(26))
	v.brand = label("", "login-wordmark-title")
	v.brand.SetVAlign(gtk.AlignCenter)
	word.Append(v.brand)
	asideWrap.AddOverlay(word)
	cols.Append(asideWrap)

	// .login-content: padding 40 32 20, a centred column, gap 10.
	content := box(true, 0, "login-content")
	content.SetSizeRequest(352, -1)
	inner := box(true, 10)
	inner.SetVExpand(true)
	inner.SetVAlign(gtk.AlignCenter)
	content.Append(inner)
	cols.Append(content)
	v.root.SetChild(cols)

	v.chooser = box(true, 12, "login-chooser")
	v.browserLbl = gtk.NewLabel("")
	v.browser = button(v.browserLbl, "login-button")
	s.wireClick(v.browser, "browserSignInBtn")
	v.chooser.Append(v.browser)
	v.note = centred(label("", "login-note"))
	v.chooser.Append(v.note)
	orRow := box(false, 12, "login-or")
	for i := 0; i < 3; i++ {
		if i == 1 {
			v.or = gtk.NewLabel("")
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
	v.subtitle = centred(label("", "login-subtitle"))
	// The dashboard link: a click goes to the presenter, which opens it.
	v.subtitle.ConnectActivateLink(func(uri string) bool {
		s.sess.ClickID("loginDashboardLink")
		return true
	})
	v.chooser.Append(v.subtitle)
	v.token = s.newField("loginTokenInput", "login-token-input")
	v.chooser.Append(v.token.e)
	v.cachedLbl = gtk.NewLabel("")
	v.cached = button(v.cachedLbl, "cached-token-btn")
	v.cached.SetVisible(false)
	s.wireClick(v.cached, "cachedTokenBtn")
	v.chooser.Append(v.cached)
	v.signInLabel = gtk.NewLabel("")
	v.signIn = button(v.signInLabel, "login-button", "btn-ghost")
	s.wireClick(v.signIn, "loginScreenBtn")
	v.chooser.Append(v.signIn)
	inner.Append(v.chooser)

	v.panel = box(true, 12, "browser-signin")
	v.panel.SetVisible(false)
	v.status = centred(label("", "login-subtitle"))
	v.panel.Append(v.status)
	v.panelNote = centred(label("", "login-note"))
	v.panel.Append(v.panelNote)
	v.pair = label("", "browser-signin-pair")
	v.pair.SetHAlign(gtk.AlignCenter)
	v.pair.SetSelectable(true)
	v.panel.Append(v.pair)
	v.codeForm = box(true, 10, "browser-signin-code")
	v.code = s.newField("browserSignInCodeInput", "login-token-input")
	v.codeForm.Append(v.code.e)
	v.codeLbl = gtk.NewLabel("")
	v.codeBtn = button(v.codeLbl, "login-button")
	s.wireClick(v.codeBtn, "browserSignInCodeBtn")
	v.codeForm.Append(v.codeBtn)
	v.panel.Append(v.codeForm)
	acts := box(false, 8, "browser-signin-actions")
	acts.SetHAlign(gtk.AlignCenter)
	v.enterLbl = gtk.NewLabel("")
	v.enterCode = button(v.enterLbl, "btn-ghost", "browser-signin-action")
	s.wireClick(v.enterCode, "browserSignInEnterCodeBtn")
	acts.Append(v.enterCode)
	v.cancelLbl = gtk.NewLabel("")
	v.cancel = button(v.cancelLbl, "btn-ghost", "browser-signin-action")
	s.wireClick(v.cancel, "browserSignInCancelBtn")
	acts.Append(v.cancel)
	v.panel.Append(acts)
	inner.Append(v.panel)

	v.message = centred(label("", "login-message"))
	inner.Append(v.message)

	// .login-tools: top 12, end 12, gap 4.
	tools := box(false, 4, "login-tools")
	tools.SetHAlign(gtk.AlignEnd)
	tools.SetVAlign(gtk.AlignStart)
	tools.SetMarginTop(12)
	tools.SetMarginEnd(12)
	v.themeGlyph = gtk.NewLabel("")
	v.themeToggle = button(v.themeGlyph, "btn-icon", "theme-toggle")
	s.wireClick(v.themeToggle, "loginThemeToggleBtn")
	tools.Append(v.themeToggle)
	v.settingsIco = newIcon(17, 17)
	v.settings = button(v.settingsIco, "btn-icon")
	s.wireClick(v.settings, "loginSettingsBtn")
	tools.Append(v.settings)
	v.root.AddOverlay(tools)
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
	setMarkup(v.subtitle, html.EscapeString(l.Subtitle)+link)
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

	// radial-gradient(circle, accent/0.16 1px, transparent 1.4px) 0 0 / 16px 16px
	for y := 0.0; y < fh; y += 16 {
		for x := 0.0; x < fw; x += 16 {
			if p, err := cairo.NewPatternRadial(x+8, y+8, 0, x+8, y+8, 1.4); err == nil {
				p.AddColorStopRGBA(0, accent.R, accent.G, accent.B, 0.16)
				p.AddColorStopRGBA(1/1.4, accent.R, accent.G, accent.B, 0.16)
				p.AddColorStopRGBA(1, accent.R, accent.G, accent.B, 0)
				cr.SetSource(p)
				cr.Rectangle(x+6, y+6, 4, 4)
				cr.Fill()
			}
		}
	}

	// radial-gradient(circle at 42% 46%, accent/0.22, transparent 62%):
	// a circle out to the farthest corner.
	cx, cy := fw*0.42, fh*0.46
	r := math.Hypot(math.Max(cx, fw-cx), math.Max(cy, fh-cy))
	if p, err := cairo.NewPatternRadial(cx, cy, 0, cx, cy, r); err == nil {
		p.AddColorStopRGBA(0, accent.R, accent.G, accent.B, 0.22)
		p.AddColorStopRGBA(0.62, accent.R, accent.G, accent.B, 0)
		cr.SetSource(p)
		cr.Paint()
	}

	if v.painter != nil {
		// translate(-50%, -60%) from the centre; mirrored in RTL, the same box.
		v.painter.Draw(canvas{cr}, fw/2-150, fh/2-180, 300, time.Now())
	}

	// ::after: linear-gradient(to top, bg 4%, transparent 42%).
	if p, err := cairo.NewPatternLinear(0, fh, 0, 0); err == nil {
		p.AddColorStopRGBA(0.04, bg.R, bg.G, bg.B, 1)
		p.AddColorStopRGBA(0.42, bg.R, bg.G, bg.B, 0)
		cr.SetSource(p)
		cr.Paint()
	}
}
