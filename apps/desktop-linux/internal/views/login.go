package views

import "github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"

// Login is #loginScreen as index.ts left it.
type Login struct {
	Shown bool

	Brand       string // .login-wordmark h1
	ThemeToggle Button // #loginThemeToggleBtn
	Settings    Button // #loginSettingsBtn

	// The chooser: browser sign-in, or the account number.
	Chooser     bool   // #loginChooser
	Browser     Button // #browserSignInBtn
	Note        string // the chooser's .login-note
	Or          string // .login-or, uppercased
	Subtitle    string // .login-subtitle's text before the link
	Link        string // #loginDashboardLink
	LinkHref    string
	Token       Field  // #loginTokenInput
	CachedToken Button // #cachedTokenBtn
	SignIn      Button // #loginScreenBtn

	// Browser sign-in in progress.
	BrowserPanel  bool   // #browserSignInPanel
	BrowserStatus string // #browserSignInStatus
	BrowserNote   string // the panel's .login-note
	PairCode      string // #browserSignInPairCode
	CodeForm      bool   // #browserSignInCodeForm
	Code          Field  // #browserSignInCodeInput
	CodeSignIn    Button // #browserSignInCodeBtn
	EnterCode     Button // #browserSignInEnterCodeBtn
	Cancel        Button // #browserSignInCancelBtn

	Message string // #loginScreenMessage
}

// Field is an <input>.
type Field struct {
	NID         int64
	Value       string
	Placeholder string
	Enabled     bool
	Shown       bool
	MaxLength   int
}

// FieldOf reads an input element.
func FieldOf(n *uitree.Node) Field {
	if n == nil {
		return Field{}
	}
	f := Field{
		NID:         n.NID,
		Value:       n.ValueOr(""),
		Placeholder: n.Attr("placeholder"),
		Enabled:     !n.Disabled,
		Shown:       !n.Hidden,
	}
	if ml := n.Attr("maxlength"); ml != "" {
		for _, c := range ml {
			if c < '0' || c > '9' {
				f.MaxLength = 0
				break
			}
			f.MaxLength = f.MaxLength*10 + int(c-'0')
		}
	}
	return f
}

// LoginOf reads the sign-in screen.
func LoginOf(d *uitree.Document) Login {
	r := reader{d}
	l := Login{Shown: r.shown("loginScreen")}
	screen := r.node("loginScreen")
	if screen == nil {
		return l
	}
	if w := screen.FindClass("login-wordmark"); w != nil {
		if h := w.FindTag("h1"); h != nil {
			l.Brand = h.TrimmedText()
		}
	}
	l.ThemeToggle = r.button("loginThemeToggleBtn")
	l.Settings = r.button("loginSettingsBtn")

	l.Chooser = r.shown("loginChooser")
	l.Browser = r.button("browserSignInBtn")
	if c := r.node("loginChooser"); c != nil {
		if n := c.FindClass("login-note"); n != nil {
			l.Note = n.TrimmedText()
		}
		if n := c.FindClass("login-or"); n != nil {
			l.Or = Upper(n.TrimmedText())
		}
		if n := c.FindClass("login-subtitle"); n != nil {
			if s := n.FindTag("span"); s != nil {
				l.Subtitle = s.TrimmedText()
			}
		}
	}
	if a := r.node("loginDashboardLink"); a != nil {
		l.Link = a.TrimmedText()
		l.LinkHref = a.Attr("href")
	}
	l.Token = FieldOf(r.node("loginTokenInput"))
	l.CachedToken = r.button("cachedTokenBtn")
	l.SignIn = r.button("loginScreenBtn")

	l.BrowserPanel = r.shown("browserSignInPanel")
	l.BrowserStatus = r.text("browserSignInStatus")
	if p := r.node("browserSignInPanel"); p != nil {
		if n := p.FindClass("login-note"); n != nil {
			l.BrowserNote = n.TrimmedText()
		}
	}
	l.PairCode = r.text("browserSignInPairCode")
	l.CodeForm = r.shown("browserSignInCodeForm")
	l.Code = FieldOf(r.node("browserSignInCodeInput"))
	l.CodeSignIn = r.button("browserSignInCodeBtn")
	l.EnterCode = r.button("browserSignInEnterCodeBtn")
	l.Cancel = r.button("browserSignInCancelBtn")

	l.Message = r.text("loginScreenMessage")
	return l
}
