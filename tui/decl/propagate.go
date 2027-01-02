package decl

import (
	"fmt"
	"sort"
	"strings"

	"github.com/yongjohnlee80/golib/decl"
	"github.com/yongjohnlee80/golib/highlight"
	"github.com/yongjohnlee80/golib/parse/qml"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/editor"
	"github.com/yongjohnlee80/golib/tui/widget/files"
	"github.com/yongjohnlee80/golib/tui/widget/terminal"
)

// PALETTE PROPAGATION — Qt's rule: "Items propagate explicit palette properties
// from parents to children." (Item.palette, Qt 6.)
//
//	Dialog {
//	    palette.window: Theme.dialog.window     // the card, and everything in it
//	    palette.windowText: Theme.dialog.windowText
//	    Text { text: "Quit?" }                  // on the card's colours
//	}
//
// A node's EFFECTIVE palette is its own roles over its parent's effective
// palette, nearest winning. Every role propagates, whether or not the node in
// between uses it — a palette is one object in Qt, not per-type fields — so a
// Flex can colour a subtree it paints nothing of. `palette` is on every type,
// as it is on every Qt Item.
//
// Propagation is LIVE, as Qt's is. A role that changes — a binding, a reload —
// restyles the nodes whose effective palette changed, through their type's
// restyle function; nothing is rebuilt, so an editor keeps its text. A role a
// reload removes is RESET ([decl.Resetter], Qt's RESET) and the node inherits
// the parent's again.
//
// The adapter learns the tree from the engine's own calls: a parent's Create
// lists its children, InsertChild and RemoveChild move them, Destroy drops
// them. Children are built before their parents, so a subtree first paints its
// own roles and is pushed its parent's when the parent is built.

// palNode is one node's place in the palette tree.
type palNode struct {
	own, eff  palette
	inh       palette // what it inherits: its parent's eff, its own roles left out
	parent    decl.NodeID
	hasParent bool
}

// restyler dresses a built widget in an effective palette. An empty palette
// must leave the widget as a build with no palette would — golib's own look.
type restyler func(c tui.Component, p palette)

func withRestyle(typeName string, fn restyler) Option {
	return func(a *Adapter) { a.declare(typeName).restyler = fn }
}

// inheritedRestyler dresses what a widget draws on its parent's ground, in the palette it inherits
// and its effective one (Type.RestyleInherited).
type inheritedRestyler func(c tui.Component, inherited, eff palette)

func withRestyleInherited(typeName string, fn inheritedRestyler) Option {
	return func(a *Adapter) { a.declare(typeName).inheritedRestyler = fn }
}

// paletteRoles is every role a document may write, by its property name.
var paletteRoles = func() map[string]Role {
	out := map[string]Role{}
	for _, r := range []Role{roleWindow, roleWindowText, roleBase, roleText, roleHighlight,
		roleHighlightedText, roleAccent, roleButton, roleButtonText, roleInactiveHighlight,
		roleInactiveHighlightText, roleMid, roleLight, roleDocumentAccent,
		roleDiffAdded, roleDiffDeleted, roleDiffChanged, roleDiffConflict} {
		out[r.prop()] = r
	}
	for i := range highlight.Styles {
		r := SyntaxRole(highlight.Style(i))
		out[r.prop()] = r
	}
	return out
}()

// isPaletteProp reports whether a property names a palette role — any
// `palette.` property, known or not, so a misspelt role is refused by name
// rather than reported as a property the type lacks.
func isPaletteProp(name string) bool {
	return strings.HasPrefix(name, "palette.") || strings.HasPrefix(name, syntaxPrefix)
}

func roleOf(name string, pos fmt.Stringer) (Role, error) {
	r, ok := paletteRoles[name]
	if !ok {
		group, what := "palette.", "a palette role"
		if strings.HasPrefix(name, syntaxPrefix) {
			group, what = syntaxPrefix, "a syntax style"
		}
		var names []string
		for n := range paletteRoles {
			if strings.HasPrefix(n, group) {
				names = append(names, strings.TrimPrefix(n, group))
			}
		}
		sort.Strings(names)
		return "", fmt.Errorf("%s is not %s; want one of %s (at %s)",
			name, what, strings.Join(names, ", "), pos)
	}
	return r, nil
}

// takePalette removes a declaration's palette roles from its properties.
func takePalette(props []qml.SpecProp) (palette, []qml.SpecProp, []string, error) {
	own := palette{}
	var rest []qml.SpecProp
	var names []string
	for _, p := range props {
		if !isPaletteProp(p.Name) {
			rest = append(rest, p)
			continue
		}
		r, err := roleOf(p.Name, p.Value.Pos)
		if err != nil {
			return nil, nil, nil, err
		}
		c, err := colorOf(p.Value)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		own[r] = c
		names = append(names, p.Name)
	}
	return own, rest, names, nil
}

// paletteBuilt records a node the adapter just built, adopts its children, and
// paints the subtree.
func (a *Adapter) paletteBuilt(id decl.NodeID, own palette, kids []decl.NodeID) {
	pn := &palNode{own: own}
	a.pal[id] = pn
	a.refresh(id)
	for _, k := range kids {
		if kn, ok := a.pal[k]; ok {
			kn.parent, kn.hasParent = id, true
			a.refresh(k)
		}
	}
}

// refresh recomputes a node's effective palette, restyles it if that changed,
// and carries a change on to its children. What the node inherits is tracked too:
// a change there dresses what it draws on its parent's ground (RestyleInherited),
// even when its own roles leave its effective palette as it was.
func (a *Adapter) refresh(id decl.NodeID) {
	pn, ok := a.pal[id]
	if !ok {
		return
	}
	var inherited palette
	if pn.hasParent {
		if parent, ok := a.pal[pn.parent]; ok {
			inherited = parent.eff
		}
	}
	eff := palette{}
	for r, c := range inherited {
		eff[r] = c
	}
	for r, c := range pn.own {
		eff[r] = c
	}
	effChanged, inhChanged := !samePalette(eff, pn.eff), !samePalette(inherited, pn.inh)
	if !effChanged && !inhChanged {
		return
	}
	pn.eff, pn.inh = eff, inherited
	if b, ok := a.nodes[id]; ok {
		c := a.contractOf(b.typ)
		if fn := c.restyler; fn != nil && effChanged {
			fn(b.comp, eff)
		}
		if fn := c.inheritedRestyler; fn != nil {
			fn(b.comp, inherited, eff)
		}
		if _, root := b.comp.(themeRoot); root && !pn.hasParent && effChanged {
			a.windowTheme(eff)
		}
	}
	if !effChanged {
		return // its children inherit its effective palette, unchanged
	}
	for _, k := range a.kids[id] {
		a.refresh(k)
	}
}

// windowTheme makes the root Window's palette the App's token theme: what a widget styled in
// tokens rather than roles wears (a toast, a resize grip), so it follows the document's theme
// instead of golib's default, light or dark as its base is. A palette that sets no highlight
// leaves the App's theme as it is.
func (a *Adapter) windowTheme(p palette) {
	a.windowPal = p
	th, ok := tokenTheme(p)
	if !ok {
		return
	}
	a.theme = &th
	if a.app != nil {
		a.app.SetTheme(a.theme)
	}
}

// themeRoot is a node whose palette, as the document's root, is the App's token theme: a Window.
// The palette refresh asks the capability rather than the type's name.
type themeRoot interface{ themesTheApp() }

func (*windowNode) themesTheApp() {}

// tokenTheme is the token theme a palette makes, each surface with the text that pairs with it:
// the base and text the background and foreground, and the page's base the surface and panel
// too (a menu, a toast, a grip), so text drawn on any of them is the text meant for it; the
// highlight the primary, the highlighted text on it; the accent, the mid the border, the
// highlight the focused border, the document accent (a theme's document.accent, where the plain
// accent is the chrome's) the page's accent token. The boost, an overlay's surface (a dialog's
// scrim), is the page darkened, so what is behind a dialog reads as dimmed. Unset roles keep
// NewTheme's derivations.
func tokenTheme(p palette) (style.Theme, bool) {
	primary, ok := p[roleHighlight]
	if !ok {
		return style.Theme{}, false
	}
	var opts []style.ThemeOption
	for _, m := range []struct {
		t style.Token
		r Role
	}{
		{style.TokenBackground, roleBase}, {style.TokenForeground, roleText},
		{style.TokenSurface, roleBase}, {style.TokenPanel, roleBase},
		{style.TokenAccent, roleAccent}, {style.TokenBorder, roleMid}, {style.TokenBorderFocused, roleHighlight},
		{style.TokenAccentDocument, roleDocumentAccent},
		{style.TokenTextOnPrimary, roleHighlightedText},
	} {
		if c, ok := p[m.r]; ok {
			opts = append(opts, style.WithToken(m.t, c))
		}
	}
	if base, ok := p[roleBase]; ok {
		if r, g, b, ok := base.RGBValues(); ok {
			dim := func(v uint8) uint8 { return uint8(float64(v) * 0.65) }
			opts = append(opts, style.WithToken(style.TokenBoost, style.RGB(dim(r), dim(g), dim(b))),
				// light or dark as the page is: an Adaptive colour takes the variant for the page the
				// document paints, never the one for the terminal's or the window's own background
				style.WithDark(style.Dark(r, g, b)))
		}
	}
	return style.NewTheme(primary, opts...), true
}

func samePalette(a, b palette) bool {
	if len(a) != len(b) {
		return false
	}
	for r, c := range a {
		if d, ok := b[r]; !ok || d != c {
			return false
		}
	}
	return true
}

// setRole is a palette role's runtime setter, for every type.
func (a *Adapter) setRole(id decl.NodeID, prop string, v qml.SpecValue) error {
	r, err := roleOf(prop, v.Pos)
	if err != nil {
		return err
	}
	c, err := colorOf(v)
	if err != nil {
		return fmt.Errorf("%s: %w", prop, err)
	}
	pn, ok := a.pal[id]
	if !ok {
		return fmt.Errorf("%s: node %d has no palette", prop, id)
	}
	pn.own[r] = c
	a.refresh(id)
	return nil
}

// Resettable implements [decl.Resetter]: a universal property with a reset (universal.go). A
// palette role is one: the node then inherits its parent's.
func (a *Adapter) Resettable(_, prop string) bool {
	u, _ := universalOf(prop)
	return u.reset != nil
}

// Reset implements [decl.Resetter].
func (a *Adapter) Reset(id decl.NodeID, prop string) error {
	u, _ := universalOf(prop)
	if u.reset == nil {
		return fmt.Errorf("%s cannot be reset", prop)
	}
	return u.reset(a, id, prop)
}

var _ decl.Resetter = (*Adapter)(nil)

// resetRole drops a node's own value for a known role, so it inherits its parent's.
func (a *Adapter) resetRole(id decl.NodeID, prop string) error {
	r := paletteRoles[prop]
	pn, ok := a.pal[id]
	if !ok {
		return fmt.Errorf("%s: node %d has no palette", prop, id)
	}
	delete(pn.own, r)
	a.refresh(id)
	return nil
}

// paletteAdopt places a child under a parent a reload spliced it into.
func (a *Adapter) paletteAdopt(parent, child decl.NodeID) {
	cn := a.pal[child]
	if a.pal[parent] == nil || cn == nil {
		return
	}
	cn.parent, cn.hasParent = parent, true
	a.refresh(child)
}

// paletteRelease takes a child from its parent: a reload removed it, or it is
// being destroyed.
func (a *Adapter) paletteRelease(child decl.NodeID) {
	if cn := a.pal[child]; cn != nil {
		cn.hasParent = false
	}
}

// ---------------------------------------------------------------- restylers
//
// One per type that takes roles. Each maps the effective palette to its
// widget's looks the one way palette.go defines, and an empty palette to
// golib's own.

func restyleText(c tui.Component, p palette) {
	c.(*core.Text).WithStyle(p.look(roleWindow, roleWindowText))
}

func restyleSplit(c tui.Component, p palette) { c.(*core.Split).WithDividerStyle(p.dividerStyle()) }

func restylePanes(c tui.Component, p palette) { c.(*core.Panes).SetDividerStyle(p.dividerStyle()) }

// dividerStyle is the look of a line between two panes. It occupies its own cells, outside both
// panes: they get the surrounding window background, and the native border token stays when a
// document does not declare a mid colour.
func (p palette) dividerStyle() style.Style {
	st := style.New().Foreground(style.TokenBorder)
	if bg, ok := p[roleWindow]; ok {
		st = st.Background(bg)
	}
	if fg, ok := p[roleMid]; ok {
		st = st.Foreground(fg)
	}
	return st
}

func restyleFrame(c tui.Component, p palette) {
	st, focused := p.frameStyles()
	c.(*core.Box).WithStyle(st).WithFocusedStyle(focused)
}

// restyleEditor gives the Editor the palette's looks. Its frame's tabs are restyleEditorTabs's.
func restyleEditor(c tui.Component, p palette) {
	st, _ := p.editorStyles()
	c.(*editor.Editor).WithStyles(st)
}

// restyleEditorTabs gives the Editor's frame's tabs (Editor.Tabs) TerminalTabs's looks in the
// palette the Editor inherits: the bar in window, a tab in button, the active one in highlight.
// The strip is its frame's row, so it wears the window's colours, not the ones an Editor sets for
// its text (a highlight that is its selection, say). A role nothing above the Editor sets is the
// Editor's own: an Editor styled alone keeps its strip in its palette.
func restyleEditorTabs(c tui.Component, inherited, eff palette) {
	p := stripPalette(inherited, eff)
	c.(*editor.Editor).Tabs().SetStyles(p.look(roleWindow, roleWindowText),
		p.look(roleButton, roleButtonText), p.look(roleHighlight, roleHighlightedText))
}

// stripPalette is the palette a node's strip wears: what it inherits, and for a role it inherits
// none of, its own effective one.
func stripPalette(inherited, eff palette) palette {
	p := palette{}
	for r, c := range eff {
		p[r] = c
	}
	for r, c := range inherited {
		p[r] = c
	}
	return p
}

func restyleStatusBar(c tui.Component, p palette) {
	st, _ := p.barStyle()
	c.(*core.StatusBar).WithBarStyle(st)
}

func restyleMenuBar(c tui.Component, p palette) {
	st, _ := p.menuStyle()
	c.(*menuBarNode).bar.WithStyle(st)
}

// restyleTerminal paints the program's default colours in the palette's text on base, as an
// Editor's page is: the terminal sits on the page's colours. Without them, the theme's.
func restyleTerminal(c tui.Component, p palette) {
	c.(*terminal.Terminal).SetDefaultLook(p.look(roleBase, roleText))
}

// restyleButton gives a Button's access key the accent's look, or with none the plain underline.
// Only the key's look changes: the button's colours are its own, or the Dialog's it sits in
// (restyleDialog), whichever restyle runs first. A Button takes no palette roles of its own:
// palette.button and palette.buttonText are a Dialog's and a FileDialog's (the README's role table),
// so a Button that sets them paints nothing different. Its color property is how a document colours
// one button.
func restyleButton(c tui.Component, p palette) {
	b := c.(*core.Button)
	hk, _ := p.hotkey() // zero without an accent: the underline
	if st := b.ButtonStyle(); st != nil || hk != (style.Style{}) {
		b.WithStyle(st.WithHotkey(hk))
	}
}

func restyleDialog(c tui.Component, p palette) {
	d := c.(*dialogNode)
	card, buttons := p.dialogStyles()
	d.modal.WithStyle(card)
	for _, b := range d.modal.Buttons() {
		b.WithStyle(buttons)
	}
	if d.chooser == nil {
		return
	}
	st, _ := p.browserStyles()
	if v, ok := d.chooser.(files.FileChooserStyler); ok {
		v.SetPaneStyles(st)
		v.SetPreviewSourceHighlighting(d.highlighters, p.syntaxStyles())
	}
}

// frameStyles are a Frame's base and focused styles: its interior and border
// on window, the border line in windowText, and in highlight while focus is
// inside it. Zero where no role was set.
func (p palette) frameStyles() (style.Style, style.Style) {
	var st, focused style.Style
	if c, ok := p[roleWindow]; ok {
		st = st.Background(c)
	}
	if c, ok := p[roleWindowText]; ok {
		// The border line, and the title written into it.
		st = st.BorderForeground(c).Foreground(c)
	}
	if c, ok := p[roleHighlight]; ok {
		focused = style.New().BorderForeground(c)
	}
	return st, focused
}
