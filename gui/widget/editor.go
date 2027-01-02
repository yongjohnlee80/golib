package widget

import (
	"image/color"
	"strconv"
	"weak"

	"github.com/yongjohnlee80/golib/gui"
	"github.com/yongjohnlee80/golib/highlight"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/editor"
)

// Dual-Mode Editor Architecture:
//
//	    +--------------------------------------------+
//	    |          Panel Chrome & Title Bar          |
//	    |   [ Title ]             [ Raw | Rendered ] |
//	    +--------------------------------------------+
//	                           |
//	           +---------------+---------------+
//	           |                               |
//	           v (View: Raw)                   v (View: Rendered)
//	+----------------------+        +-----------------------+
//	| Monospace Text View  |        | Renderer Engine       |
//	|  - Syntax Highlight  |        |  (e.g., Markdown,     |
//	|  - Line number gutter|        |   HTML, Diagrams)     |
//	|  - Column ruler guide|        |  - Proportional fonts |
//	|  - Cursor & selections|       |  - Embedded widgets   |
//	+----------------------+        +-----------------------+
//	           \                               /
//	            \                             /
//	             v                           v
//	    +--------------------------------------------+
//	    |  Shared EditorCore (Keymaps, Undo, Buffer) |
//	    +--------------------------------------------+
//
// Editor is a full-featured text editor embedded inside a [Panel]. It combines standard
// terminal editor semantics (undo/redo, registers, modal keybindings, syntax highlighting)
// with high-resolution pixel layout and rich vector rendering.
//
// In Raw mode, the document renders in crisp monospace cells with exact column guides, line gutters,
// and selection spans. In Rendered mode, the document transforms through a [Renderer] (such as
// [MarkdownRenderer]) into styled prose with proportional fonts, tables, and vector diagrams.
// Toggling between modes occurs via the title bar switch or Ctrl+T.
type Editor struct {
	panel *Panel // a field, not embedded: Panel's methods call each other on their receiver

	core      *editor.EditorCore
	body      *editorBody
	stack     *editorStack // the Panel's content: the body, and the document view
	layout    *pixelLayout
	keepPlace bool // a text set keeps the reader's place (SetKeepPlace, ReplaceValue)
	menu      *editor.EditorMenu
	pointer   *editor.EditorPointer // the press, the drag and its auto-scroll, the menu's keys (editor_body.go)
	cmdline   *editor.CommandLine   // the ':' prompt, shared with the terminal's Editor
	sw        *modeSwitch
	tabs      *core.TabStrip // the host's tabs on the title bar (Tabs)

	// onScroll is told the first line shown at each change, toldTop the line it was told last, and
	// pendingTop a SetTopLine made before the view was first drawn (-1: none); lineStyle is each
	// line's own look (editor_scroll.go)
	onScroll   func(top int)
	toldTop    int
	pendingTop int
	lineStyle  func(line int) (style.Style, bool)

	// doc is the Rendered state: the view chosen (View), whether the document can render, and the
	// whole-document Rendered view (editor_document.go). The Renderer is the editor's own.
	doc      editor.DocumentSlot
	drawn    editor.EditorView // the view the layout was last made for (applyShown)
	render   Renderer
	fontSize float32

	caret    style.Color // the caret's colour (SetCursorColor); the default is the text's
	caretSet bool

	wrap      core.WrapMode // WrapNone (the default) or WrapSoft: the Raw view's long lines
	numbers   bool          // a gutter of line numbers at the left
	signs     bool          // a column of signs left of them (SetSignColumn)
	numberCol style.Color   // the numbers' colour (SetLineNumberColor); muted otherwise
	numberSet bool
	ruler     int         // a guide at this column, 1-based, in the Raw view; 0 for none
	page      style.Style // the cells' look the view reads its colours from (SetPageStyle)
	// cellPitch: a pane in a grid of cells, each line one cell high (WithEditorCellPitch)
	cellPitch bool
}

// EditorOption sets up an Editor under construction.
type EditorOption func(*editorConfig)

type editorConfig struct {
	core     []editor.CoreOption
	render   Renderer
	doc      DocumentView
	view     editor.EditorView
	menu     bool
	noCmd    bool // the ':' prompt is off (WithCommandLine(false))
	rows     func(*editor.EditorCore) []core.MenuItemModel
	panel    []PanelOption
	fontSize float32
	wrap     core.WrapMode
	numbers  bool
	ruler    int
	// onScroll and lineStyle are the host's: told the top line, and each line's look (editor_scroll.go)
	onScroll  func(top int)
	lineStyle func(line int) (style.Style, bool)
	cellPitch bool
}

// WithRenderer gives the Editor a Rendered mode drawn by r.
func WithRenderer(r Renderer) EditorOption { return func(c *editorConfig) { c.render = r } }

// WithCore configures the editor's behaviour, as the tui Editor's options do.
func WithCore(opts ...editor.CoreOption) EditorOption {
	return func(c *editorConfig) { c.core = append(c.core, opts...) }
}

// WithContextMenu turns the right-click menu on, with build's rows; nil build: the stock rows
// (Undo, Redo, Copy, Cut, Paste).
func WithContextMenu(build func(c *editor.EditorCore) []core.MenuItemModel) EditorOption {
	return func(c *editorConfig) { c.menu, c.rows = true, build }
}

// WithView starts the Editor in v; Rendered without a renderer or a document view is drawn Raw.
func WithView(v editor.EditorView) EditorOption { return func(c *editorConfig) { c.view = v } }

// WithPanel configures the Editor's Panel: its title, and whether it moves, resizes or closes.
func WithPanel(opts ...PanelOption) EditorOption {
	return func(c *editorConfig) { c.panel = append(c.panel, opts...) }
}

// WithFontSize sets the text's size in logical pixels; 0 is the window's text size.
func WithFontSize(px float32) EditorOption { return func(c *editorConfig) { c.fontSize = px } }

// WithWrap selects how the Raw view shows a line wider than the editor: tuiwidget.WrapNone (the
// default, as the tui Editor's) keeps it on one row and scrolls sideways; tuiwidget.WrapSoft wraps
// it at the editor's width. The Rendered view always wraps: it is prose, read, not columns.
func WithWrap(m core.WrapMode) EditorOption { return func(c *editorConfig) { c.wrap = m } }

// WithLineNumbers shows each line's number in a gutter at the left.
func WithLineNumbers(v bool) EditorOption { return func(c *editorConfig) { c.numbers = v } }

// WithEditorCellPitch lays the editor out as a pane in a grid of cells, as the merge view's panes
// beside the connectors it draws in cells: no title bar, no room above the text, the text in the
// cells' font with each line one cell high, and scrolled by whole lines, so the n-th line shown is
// on the pane's n-th row. It is for a Raw editor.
func WithEditorCellPitch() EditorOption { return func(c *editorConfig) { c.cellPitch = true } }

// WithRuler marks column col (1-based) of the Raw view with a vertical guide; 0 draws none.
func WithRuler(col int) EditorOption { return func(c *editorConfig) { c.ruler = max(col, 0) } }

// NewEditor is an Editor.
func NewEditor(opts ...EditorOption) *Editor {
	var cfg editorConfig
	for _, o := range opts {
		if o != nil { // a nil option is no option
			o(&cfg)
		}
	}
	e := &Editor{core: editor.NewEditorCore(cfg.core...), render: cfg.render, fontSize: cfg.fontSize,
		wrap: core.WrapNone, numbers: cfg.numbers, ruler: cfg.ruler,
		onScroll: cfg.onScroll, lineStyle: cfg.lineStyle, pendingTop: -1, cellPitch: cfg.cellPitch}
	e.doc.PutDocument(cfg.doc)
	if cfg.wrap == core.WrapSoft {
		e.wrap = core.WrapSoft
	}
	e.layout = newPixelLayout(e)
	e.body = &editorBody{e: e}
	e.sw = newModeSwitch(e)
	e.menu = editor.NewEditorMenu(e.body, e.core)
	e.pointer = editor.NewEditorPointer(e.core, e.menu, bodyPointer{e.body})
	if cfg.rows != nil {
		build := cfg.rows
		e.menu.SetRows(func() []core.MenuItemModel { return build(e.core) })
	}
	e.menu.SetEnabled(cfg.menu)
	e.cmdline = editor.NewCommandLine(e.body, e.core)
	e.cmdline.SetEnabled(!cfg.noCmd)
	e.stack = newEditorStack(e)
	e.tabs = core.NewTabStrip()
	// the host's tabs at the bar's left, in all its room up to Raw | Rendered at its right
	e.panel = NewPanel(e.stack, append([]PanelOption{WithTitleLeading(e.tabs), WithTitleTrailing(e.sw)}, cfg.panel...)...)
	e.panel.bare = cfg.cellPitch
	// the strip's bar is the title bar's own colour, the panel's as it painted it last. The callback
	// holds the panel weakly: the registry is global, and a callback holding the editor (or anything
	// that holds its strip) would keep the strip, its weak key, alive, and every editor with it
	panel := weak.Make(e.panel)
	gui.OnPanelBar(e.tabs, func() (color.NRGBA, bool) {
		p := panel.Value()
		if p == nil {
			return color.NRGBA{}, false
		}
		return p.barFill, p.barFill.A != 0
	})
	// Ctrl+T, or whatever the keymap binds ActToggleRendered to: with no renderer there is no
	// Rendered view, so the key bubbles.
	e.core.SetToggleRendered(func() bool {
		if !e.canRender() {
			return false
		}
		e.toggleMode()
		return true
	})
	// list and table editing are for the prose and its tables, as the cell editor's: one owner of
	// which lines take them (tui/widget's MarkdownListWhere)
	if md, ok := e.render.(StructureRenderer); ok {
		e.core.SetListEditingWhere(editor.MarkdownListWhere(e.core, md))
	}
	e.SetView(cfg.view)
	return e
}

var (
	_ tui.Component      = (*Editor)(nil)
	_ tui.NativeReporter = (*Editor)(nil)
	_ tui.NativeScoper   = (*Editor)(nil)
	_ tui.Hideable       = (*Editor)(nil)
)

// Panel is the window the editor sits in: its title bar, and where it is in a Float.
func (e *Editor) Panel() *Panel { return e.panel }

// The Editor is its Panel to tui: the Panel lays out, paints and takes the title bar's input,
// with its children mounted under the Editor.

// Init initializes the Editor's panel hierarchy.
func (e *Editor) Init(ctx *tui.Context) { e.panel.Init(ctx) }

// Context is the Context the Editor is mounted under, nil before: a popup or a menu may open over it
// (core.ContextOwner), at a place in its own frame (PlaceRect).
func (e *Editor) Context() *tui.Context { return e.panel.ctx }

// Layout measures and positions the Editor within the given constraints.
func (e *Editor) Layout(c tui.Constraints) tui.Size { return e.panel.Layout(c) }

// Render paints the Editor onto the given surface.
func (e *Editor) Render(s tui.Surface) { e.panel.Render(s) }

// HandleEvent forwards input events to the internal panel.
func (e *Editor) HandleEvent(ev tui.Event) bool { return e.panel.HandleEvent(ev) }

// ResolvePointerPress exposes the Panel's configured window gesture reservation.
func (e *Editor) ResolvePointerPress(ev tui.MouseEvent) (tui.Action, bool) {
	return e.panel.ResolvePointerPress(ev)
}

// ResolveCaptureEscape resolves only a held window gesture's cancellation.
func (e *Editor) ResolveCaptureEscape(ev tui.KeyEvent) (tui.Action, bool) {
	return e.panel.ResolveCaptureEscape(ev)
}

// HandleAction forwards window operations under the Editor node's handler identity.
func (e *Editor) HandleAction(inv tui.ActionInvocation) bool { return e.panel.HandleAction(inv) }

// WindowBehavior exposes window capabilities separately from the editing Core.
func (e *Editor) WindowBehavior() *core.WindowCore { return e.panel.WindowBehavior() }
func (e *Editor) NativeView() (any, bool)          { return e.panel.NativeView() }
func (e *Editor) NativeScope() tui.NativeScope     { return e.panel.NativeScope() }
func (e *Editor) Visible() bool                    { return e.panel.Visible() }

// Core is the editor's behaviour: its text, cursor, modes and keymap.
func (e *Editor) Core() *editor.EditorCore { return e.core }

// ContextMenu is the editor's right-click menu: off unless turned on (WithContextMenu, or
// ContextMenu().SetEnabled), its rows the stock ones or a consumer's.
func (e *Editor) ContextMenu() *editor.EditorMenu { return e.menu }

// Tabs is the strip at the title bar's left, in all its room up to Raw | Rendered: the host's tabs
// (its open buffers, say), which the host sets and hears chosen. With none set it takes no room;
// SetLabelFit lets its tabs widen into the room it has.
func (e *Editor) Tabs() *core.TabStrip { return e.tabs }

// SetTabsShown takes the strip (Tabs) off the title bar, or puts it back: a host that shows its tabs
// elsewhere, in a row over several editors, leaves the bar to the title and Raw | Rendered. On by
// default.
func (e *Editor) SetTabsShown(on bool) { e.tabs.SetVisible(on) }

// TabsShown reports whether the title bar has the strip (SetTabsShown).
func (e *Editor) TabsShown() bool { return e.tabs.Visible() }

// View is the view the user chose: Rendered stays the choice while a document that cannot render
// is drawn Raw (ShownView), so the next one that can is drawn Rendered again.
func (e *Editor) View() editor.EditorView { return e.doc.Chosen() }

// ShownView is the view drawn now: Rendered only when it is chosen and the document can render.
func (e *Editor) ShownView() editor.EditorView { return e.doc.Drawn(e.render != nil) }

// SetView chooses Raw or Rendered (tuiwidget.ViewChooser). Rendered is drawn when the document can
// render (a renderer or a document view, and the Rendered view not turned off, SetRenderedEnabled);
// otherwise Raw is drawn and Rendered kept as the choice. Rendered Markdown edits lists as a
// writer's editor does (EditorCore.SetListEditing): Enter continues an item, Tab nests it. Raw is
// the source as typed.
func (e *Editor) SetView(v editor.EditorView) {
	e.doc.Choose(v)
	e.applyShown()
}

// applyShown makes the editor draw ShownView, after the choice or the document's renderability
// changed: list editing, the document view, and the layout, which is made again (scrolled to the
// cursor) only when the view drawn changed.
func (e *Editor) applyShown() {
	shown := e.ShownView()
	_, md := e.render.(StructureRenderer)
	e.core.SetListEditing(shown == editor.ViewRendered && md && !e.doc.Active())
	// before the early return: the view follows SetRenderedDocument even when the view drawn does not
	e.showDocument(shown == editor.ViewRendered && e.doc.Active())
	if shown == e.drawn && e.layout.blocks != nil {
		e.sw.MarkDirty() // the switch shows the choice, which may have changed
		return
	}
	e.drawn = shown
	e.layout.invalidate()
	e.layout.scroll, e.layout.left = 0, 0
	if ln, col := e.core.Line(); e.layout.sh != nil {
		e.layout.Reveal(ln, col)
	}
	e.body.MarkDirty()
	e.sw.MarkDirty()
}

// canRender reports whether the Rendered view is available: a renderer or a document view turned
// on, and not turned off.
func (e *Editor) canRender() bool { return e.doc.CanRender(e.render != nil) }

// RenderAvailable reports whether the Rendered view is available for the document shown: what the
// Raw | Rendered switch shows faint when it is not.
func (e *Editor) RenderAvailable() bool { return e.canRender() }

// SetModeSwitch is the decl `modeSwitch` property, which the cell Editor reads to show its switch
// on its first row: the window's editor always has its switch on its title bar, so it changes
// nothing here.
func (e *Editor) SetModeSwitch(bool) {}

// SetRenderedEnabled says whether this document can be Rendered, keeping the renderer: a host turns
// it off for a document its renderer does not read (Markdown's renderer and a Go file, say), and
// on again for one it does. Off, Raw is drawn but the choice kept (View); on again, the choice is
// drawn. While off the keymap's toggle is not consumed, and the title bar's Rendered segment is
// faint.
func (e *Editor) SetRenderedEnabled(on bool) {
	if !e.doc.SetEnabled(on) {
		return
	}
	e.applyShown()
	e.sw.MarkDirty()
}

// RenderedEnabled reports whether the Rendered view is turned on (it also needs a renderer).
func (e *Editor) RenderedEnabled() bool { return e.doc.Enabled() }

// Relayout lays every block out again as it is next drawn, its text unchanged: a host's renderer
// drawing from more than the text (a file beside the document, say) calls it once that changed.
// The cursor and the mode stay as they are, and the scroll too, kept within the text.
func (e *Editor) Relayout() {
	e.layout.relayout()
	e.body.MarkDirty()
}

// toggleMode toggles the view chosen between Raw and Rendered.
func (e *Editor) toggleMode() {
	if e.View() == editor.ViewRaw {
		e.SetView(editor.ViewRendered)
	} else {
		e.SetView(editor.ViewRaw)
	}
}

// SetContextMenu turns the right-click menu on or off.
func (e *Editor) SetContextMenu(on bool) { e.menu.SetEnabled(on) }

// OpenContextMenu opens the right-click menu from the keyboard, as a right press on the caret's
// cell would: below its line, as the terminal's Editor does. Shift+F10 and the Menu key call it while the menu is on.
// False when the menu is off or the caret is not on the screen.
func (e *Editor) OpenContextMenu() bool { return e.pointer.OpenMenu() }

// SetContextMenuRows gives the right-click menu build's rows, built each time it opens, and turns
// it on: what WithContextMenu does, for an Editor something else constructed (a QML style). nil
// build is the stock rows (Undo, Redo, Copy, Cut, Paste). A row's CoreMenuAction runs on the
// editor's core when the row is chosen.
func (e *Editor) SetContextMenuRows(build func(c *editor.EditorCore) []core.MenuItemModel) {
	if build == nil {
		e.menu.SetRows(nil)
	} else {
		e.menu.SetRows(func() []core.MenuItemModel { return build(e.core) })
	}
	e.menu.SetEnabled(true)
}

// SetKeyset changes the editing profile (Vim, Nano, Standard).
func (e *Editor) SetKeyset(ks editor.Keyset) { e.core.SetKeyset(ks); e.body.MarkDirty() }

// SetReadOnly makes the editor a viewer: motions and yank only. In Rendered mode a
// viewer renders every block, the cursor's row included — nothing is edited, so no
// row needs its source at hand.
func (e *Editor) SetReadOnly(v bool) { e.core.SetReadOnly(v); e.body.MarkDirty() }

// SetValue replaces the text, as a load does, and scrolls to its top.
func (e *Editor) SetValue(s string) {
	e.core.SetValue(s)
	e.layout.scroll = 0
	e.body.MarkDirty()
	if e.doc.Shown() {
		e.doc.Document().ShowDocument([]byte(s))
	}
}

// SetKeepPlace makes a text set keep the reader's place, as ReplaceValue does: decl's keepPlace.
func (e *Editor) SetKeepPlace(v bool) { e.keepPlace = v }

// KeepsPlace reports whether a text set keeps the reader's place (SetKeepPlace).
func (e *Editor) KeepsPlace() bool { return e.keepPlace }

// ReplaceValue replaces the text as SetValue does, but keeps the reader's place: the cursor on
// its line and column as far as the new text has them, and the scroll. It is for a viewer a
// program refreshes (decl's keepPlace), which scrolling must not lose each time.
func (e *Editor) ReplaceValue(s string) {
	at, scroll := e.core.Cursor(), e.layout.scroll
	e.SetValue(s)
	e.core.SetCursor(at)
	e.layout.scroll = scroll // after SetCursor's reveal: the wheel moves the view, not the cursor
}

// SetCursorPosition puts the cursor pos characters from the start, a line break one.
func (e *Editor) SetCursorPosition(pos int) { e.core.SetCursorPosition(pos); e.body.MarkDirty() }

// SetCursorColor colours the caret; the default colour is the text's.
func (e *Editor) SetCursorColor(c style.Color) {
	e.caret, e.caretSet = c, !c.IsDefault()
	e.body.MarkDirty()
}

// SetWrap selects tuiwidget.WrapNone or tuiwidget.WrapSoft while the editor runs, as WithWrap
// does at construction, and normalizes a mode it does not know to WrapNone as WithWrap does; the
// cursor stays where it is.
func (e *Editor) SetWrap(m core.WrapMode) {
	if m != core.WrapSoft {
		m = core.WrapNone
	}
	if e.wrap == m {
		return
	}
	e.wrap = m
	e.layout.invalidate()
	e.layout.left = 0
	if ln, col := e.core.Line(); e.layout.sh != nil {
		e.layout.Reveal(ln, col)
	}
	e.body.MarkDirty()
}

// Wrap is how the Raw view shows long lines.
func (e *Editor) Wrap() core.WrapMode { return e.wrap }

// SetLineNumbers shows or hides the gutter of line numbers.
func (e *Editor) SetLineNumbers(v bool) {
	if e.numbers == v {
		return
	}
	e.numbers = v
	e.layout.invalidate()
	e.body.MarkDirty()
}

// LineNumbers reports whether the gutter shows.
func (e *Editor) LineNumbers() bool { return e.numbers }

// GutterWidth is the columns the signs and the line numbers take, the gaps after them included, as the
// tui Editor counts them: two and a gap of one for the signs; the widest number, four digits at least, and
// two blank columns. 0 while both are hidden.
func (e *Editor) GutterWidth() int {
	w := 0
	if e.signs {
		w = signCells
	}
	if e.numbers {
		w += max(len(strconv.Itoa(e.core.LineCount())), 4) + gutterGap
	}
	return w
}

// gutterGap is the blank columns between the line numbers and the text.
const gutterGap = 2

// SetLineNumberColor gives the line numbers a colour of their own; muted otherwise.
func (e *Editor) SetLineNumberColor(c style.Color) {
	e.numberCol, e.numberSet = c, !c.IsDefault()
	e.body.MarkDirty()
}

// SetRuler moves the Raw view's guide to column col (1-based); 0 removes it.
func (e *Editor) SetRuler(col int) {
	e.ruler = max(col, 0)
	e.body.MarkDirty()
}

// Ruler is the guide's column; 0 for none.
func (e *Editor) Ruler() int { return e.ruler }

// SetPageStyle is the look of the cells under the text, which the view takes its text and page
// colours from: a palette's text on base. The zero Style is the terminal theme's default.
func (e *Editor) SetPageStyle(st style.Style) {
	e.page = st
	e.layout.invalidate()
	e.body.MarkDirty()
}

// pageColors are the page's text and background: the page style's (SetPageStyle, a theme's base
// and text), else the colours of the body's first cell nothing covers. The style comes first, and
// no covered cell is read: a cell is what is composed on screen, and a floating panel over the
// editor (an explorer's highlighted row) would lend the whole page its colours. A body wholly
// covered keeps the colours it had.
func (e *Editor) pageColors(c gui.Canvas, th *style.Theme) (fg, bg color.NRGBA) {
	fg, bg, ok := openColors(c, -1)
	if !ok {
		fg, bg = e.layout.th.Text, e.layout.th.Background
	}
	dark := isDark(bg)
	if v, set := e.page.GetBackground(); set {
		if col, ok := colorOf(v, th, dark, gui.PaletteOf(c)); ok {
			bg, dark = col, isDark(col)
		}
	}
	if v, set := e.page.GetForeground(); set {
		if col, ok := colorOf(v, th, dark, gui.PaletteOf(c)); ok {
			fg = col
		}
	}
	return fg, bg
}

// theme is what the text is drawn with: the colours of the cells under it, the tui theme's
// accent and muted text, and fonts at the window's text size (textPx) unless WithFontSize set one.
func (e *Editor) theme(fg, bg color.NRGBA, textPx float32, th *style.Theme, pal gui.Palette) Theme {
	size := e.fontSize
	if size <= 0 {
		size = max(textPx, 10)
	}
	t := Theme{Text: fg, Background: bg,
		Muted:          mix(fg, bg, 0.55),
		Accent:         defaultAccent,
		CodeBackground: mix(fg, bg, 0.08),
		Prose:          gui.Font{Size: size * 1.05},
		Mono:           gui.Font{Family: gui.CellFamily, Size: size},
	}
	dark := isDark(bg)
	t.LineNumbers = t.Muted
	if e.caretSet {
		if c, ok := colorOf(e.caret, th, dark, pal); ok {
			t.Caret = c
		}
	}
	if th != nil {
		if c, ok := colorOf(th.Color(style.TokenAccent), th, dark, pal); ok {
			t.Accent = c
		}
		if c, ok := colorOf(th.Color(style.TokenTextMuted), th, dark, pal); ok {
			t.Muted, t.LineNumbers = c, c
		}
	}
	if e.numberSet {
		if c, ok := colorOf(e.numberCol, th, dark, pal); ok {
			t.LineNumbers = c
		}
	}
	// the Raw view's Markdown colours (parse/markdown's Highlighter) for the Rendered view
	for k := range highlight.Styles {
		if st, ok := e.core.SyntaxStyle(highlight.Style(k)); ok {
			if fg, set := st.GetForeground(); set {
				if c, ok := colorOf(fg, th, dark, pal); ok {
					t.Syntax[k] = c
				}
			}
		}
	}
	for _, s := range []struct {
		k  highlight.Style
		to *color.NRGBA
	}{
		// the roles both editors read their Rendered looks by (tui/widget's)
		{editor.MarkdownHeadingStyle, &t.Heading}, {editor.MarkdownStrongStyle, &t.Strong}, {editor.MarkdownEmphStyle, &t.Emph},
		{editor.MarkdownCodeStyle, &t.Code}, {editor.MarkdownLinkStyle, &t.Link}, {editor.MarkdownMarkerStyle, &t.Marker},
		{editor.MarkdownQuietStyle, &t.Quiet}, {editor.MarkdownWikiStyle, &t.Wiki}, {editor.MarkdownTagStyle, &t.Tag},
	} {
		if st, ok := e.core.SyntaxStyle(s.k); ok {
			if fg, set := st.GetForeground(); set {
				if c, ok := colorOf(fg, th, dark, pal); ok {
					*s.to = c
				}
			}
		}
	}
	return t
}

// modeSwitch is the title bar's [ Raw | Rendered ] control: tui/widget's ModeSwitch (its cells, its
// layout and its click, shared with the cell Editor's) drawn natively as a pill.
type modeSwitch struct {
	*editor.ModeSwitch
	e *Editor
}

// newModeSwitch is e's switch.
func newModeSwitch(e *Editor) *modeSwitch {
	return &modeSwitch{ModeSwitch: editor.NewModeSwitch(e), e: e}
}

const (
	switchRaw      = editor.ModeSwitchRaw
	switchSep      = editor.ModeSwitchSep
	switchRendered = editor.ModeSwitchRendered
)

// The native switch is a segmented control on the bar: a pill with a hairline border, split at
// the separator's cell, the current segment filled with a soft tint of the accent and its label
// in the text colour, the other muted. Rendered unavailable is fainter still. The segments sit on
// the cells HandleEvent hit-tests, so a click lands where it is drawn.
func (s *modeSwitch) NativeView() (any, bool)      { return gui.ViewFunc(s.paint), true }
func (s *modeSwitch) NativeScope() tui.NativeScope { return tui.ScopeSubtree }

// paint renders the segmented Raw/Rendered mode switch pill control onto the canvas.
func (s *modeSwitch) paint(c gui.Canvas) {
	text, fill, page := s.e.panel.BarColors()
	if text == (color.NRGBA{}) { // the bar not painted yet: the page and the cells' text
		page = c.Backdrop()
		text, _, _ = openColors(c, -1)
		fill = mix(text, page, 0.06)
	}
	accent := s.e.layout.th.Accent
	if accent == (color.NRGBA{}) {
		accent = defaultAccent
	}
	cell, size := c.CellSize(), c.Size()
	c.FillRect(gui.Rect{W: size.W, H: size.H}, gui.Solid(fill))
	h := cell.H * 0.74
	pill := gui.Rect{X: 0.5, Y: (cell.H - h) / 2, W: size.W - 1, H: h}
	split := (float32(len(switchRaw)) + 0.5) * cell.W
	segs := [2]gui.Rect{{X: pill.X, Y: pill.Y, W: split - pill.X, H: h}, {X: split, Y: pill.Y, W: pill.X + pill.W - split, H: h}}
	cur := 0
	if s.e.View() == editor.ViewRendered {
		cur = 1
	}
	c.Sub(segs[cur]).FillRRect(gui.Rect{X: pill.X - segs[cur].X, Y: 0, W: pill.W, H: h}, h/2, gui.Solid(mix(accent, page, 0.30)))
	c.StrokeRRect(pill, h/2, 1, gui.Solid(mix(text, page, 0.22)))
	c.FillRect(gui.Rect{X: split, Y: pill.Y + h*0.2, W: 1, H: h * 0.6}, gui.Solid(mix(text, page, 0.22)))
	f := gui.Font{Size: c.TextSize() * 0.86}
	for i, label := range [2]string{"Raw", "Rendered"} {
		col := mix(text, page, 0.58)
		switch {
		case i == cur:
			col = text
		case i == 1 && !s.e.canRender():
			col = mix(text, page, 0.30)
		}
		t := c.Text().Layout(label, f, 0)
		r := segs[i]
		c.DrawText(t, gui.Pt(r.X+(r.W-t.Width)/2, r.Y+(h-t.Height)/2), gui.Solid(col))
	}
}
