// Package decl provides the native vector styling adapter for golib/tui's declarative QML vocabulary.
//
// Declarative QML Component Binding Pipeline:
//
//	    +--------------------------------------------+
//	    | Declarative Document Specification (QML)   |
//	    |  Editor { wrap: true, view: Rendered }     |
//	    +--------------------------------------------+
//	                           |
//	                           v
//	    +--------------------------------------------+
//	    |  tuidecl.WithStyle(decl.Native(...))       |
//	    +--------------------------------------------+
//	               /                      \
//	              v                        v
//	+---------------------------+  +---------------------------+
//	| Editor Type Interceptor   |  | HTMLView Type Interceptor |
//	| -> gui/widget.Editor      |  | -> widget.BindHTML(v)     |
//	| -> Pixel rendered view    |  | -> Pixel layout & vectors |
//	| -> Shared diagram chain   |  | -> Shared diagram chain   |
//	+---------------------------+  +---------------------------+
//
// A Program running on gui's backend adopts this style via tuidecl.WithStyle(decl.Native()).
// Documents specifying `Editor { }` or `HTMLView { }` receive native vector rendering, sub-cell
// typography, and smooth diagrams while preserving identical declarative contracts; a
// `TableView { cellCursor: true }` keeps tui's DataTable and its core, laid out and drawn in pixels
// (widget.BindTable); a `MergeView { }`'s three panes are native Editors in the cells' pitch
// (widget.MergePane), its connectors and bar cells beside them.
package decl

import (
	"github.com/yongjohnlee80/golib/gui/widget"
	"github.com/yongjohnlee80/golib/tui"
	tuidecl "github.com/yongjohnlee80/golib/tui/decl"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/editor"
	"github.com/yongjohnlee80/golib/tui/widget/htmlview"
	"github.com/yongjohnlee80/golib/tui/widget/mergeview"
	"maps"
)

// NativeOption configures optional renderers, document views, and diagram fallbacks on the native style.
type NativeOption func(*native)

type native struct {
	renderers map[string]func(tuidecl.RendererSpec) widget.Renderer
	documents map[string]func(tuidecl.DocumentSpec) widget.DocumentView
	fallback  widget.Diagrammer // what native Mermaid declines; nil: drawn as code
	diagrams  widget.Diagrammer // the style's one chain and cache, made on first use
	markdown  []widget.MarkdownOption
}

// WithMarkdownOptions adds construction options to the style's built-in Markdown renderers,
// after each declaration's settings. Custom WithRendererFor factories own their own options.
func WithMarkdownOptions(opts ...widget.MarkdownOption) NativeOption {
	return func(n *native) { n.markdown = append(n.markdown, opts...) }
}

// WithDiagramFallback draws what golib's native Mermaid declines (a diagram type it does not
// draw, one over a limit) with d: an application's own renderer, such as one through a headless
// browser. Without it, such a fence stays code.
func WithDiagramFallback(d widget.Diagrammer) NativeOption {
	return func(n *native) { n.fallback = d }
}

// diagramChain is the style's Diagrams: one chain, so one cache, shared by every renderer the
// style builds, which is every editor in its window.
func (n *native) diagramChain() widget.Diagrammer {
	if n.diagrams == nil {
		n.diagrams = widget.Diagrams(n.fallback)
	}
	return n.diagrams
}

// WithRendererFor makes the renderer of a spec of kind (its RendererKind) with f: a consumer's
// own renderer, declared through its own spec type and tuidecl.RendererNode. "markdown" is built
// in; f for it replaces golib's. A spec whose kind has no renderer leaves the Editor Raw only.
func WithRendererFor(kind string, f func(tuidecl.RendererSpec) widget.Renderer) NativeOption {
	return func(n *native) { n.renderers[kind] = f }
}

// WithDocumentViewFor makes the document view of a spec of kind (its DocumentKind) with f: a
// consumer's own, declared through its own spec type and tuidecl.DocumentNode. "html" is built in;
// f for it replaces golib's. A spec whose kind has no maker leaves the Editor without one.
func WithDocumentViewFor(kind string, f func(tuidecl.DocumentSpec) widget.DocumentView) NativeOption {
	return func(n *native) { n.documents[kind] = f }
}

// htmlDocument is golib's document view for an HTMLDocumentView declaration: an HTMLView laid out
// in pixels, which a host reaches through the Editor's DocumentView. Its pre class="mermaid" draw
// through the style's one chain.
func (n *native) htmlDocument(tuidecl.DocumentSpec) widget.DocumentView {
	v := htmlview.NewHTMLView(widget.WithHTMLDiagrams(n.diagramChain()))
	widget.BindHTML(v)
	return v
}

// Native is gui's style. It replaces Editor, lays HTMLView out in pixels (the same tui widget, so
// a host reaches it by id either way), wraps a TableView with a cellCursor so its DataTable is
// laid out in pixels over the same core, and gives a MergeView native panes; every other type
// stays tui's.
func Native(opts ...NativeOption) tuidecl.Style {
	n := &native{renderers: map[string]func(tuidecl.RendererSpec) widget.Renderer{},
		documents: map[string]func(tuidecl.DocumentSpec) widget.DocumentView{}}
	n.documents["html"] = n.htmlDocument
	n.renderers["markdown"] = n.markdownRenderer
	for _, o := range opts {
		if o != nil { // a nil option is no option
			o(n)
		}
	}
	ed, _ := tuidecl.StandardType("Editor")
	ed.Build = n.buildEditor
	ed.Setters = editorSetters()
	ed.Restyle = restyleEditor
	ed.RestyleInherited = restyleEditorTabs
	hv, _ := tuidecl.StandardType("HTMLView")
	build := hv.Build
	hv.Build = func(b tuidecl.Build) (tui.Component, []string, error) {
		c, consumed, err := build(b)
		if v, ok := c.(*htmlview.HTMLView); ok && err == nil {
			widget.BindHTML(v)                           // laid out in pixels and drawn natively, the same widget to the host
			widget.WithHTMLDiagrams(n.diagramChain())(v) // its pre class="mermaid", through the style's one chain
		}
		return c, consumed, err
	}
	mv, _ := tuidecl.StandardType("MergeView")
	mv.Build = tuidecl.BuildMergeViewWith(mergeview.Options{NewPane: widget.MergePane}) // its connectors and bar stay cells
	mv.Restyle = restyleMergeView
	return tuidecl.Style{Name: "native", Types: []tuidecl.Type{ed, hv, mv}, Wrap: map[string]func(tui.Component){
		// a cell-cursor TableView's DataTable, laid out in pixels and drawn natively over the same
		// core; a row-cursor TableView has none, and keeps tui's rendering
		"TableView": func(c tui.Component) {
			if d := tuidecl.TableOf(c); d != nil {
				widget.BindTable(d)
			}
		},
	}}
}

// markdownRenderer is golib's renderer for a MarkdownRenderer declaration. It reads the spec's
// headingScale, and its mermaid flag: a mermaid fence is drawn as its diagram, natively (a
// flowchart) or by the style's fallback, through the style's one chain.
func (n *native) markdownRenderer(s tuidecl.RendererSpec) widget.Renderer {
	var opts []widget.MarkdownOption
	if m, ok := s.(tuidecl.MarkdownSpec); ok {
		opts = append(opts, widget.WithCodeLanguages(m.SourceLanguages))
		if m.HeadingScale > 0 {
			opts = append(opts, widget.WithHeadingScale(m.HeadingScale))
		}
		if m.Mermaid {
			opts = append(opts, widget.WithDiagrams(n.diagramChain()))
		}
	}
	return widget.NewMarkdownRenderer(append(opts, n.markdown...)...)
}

// buildEditor builds gui's Editor from the declaration tui's Editor reads: the same text, the
// same listeners on its core, the same highlighter attached, a renderer from its spec, and a
// document view from its (off until the host turns it on for a document).
func (n *native) buildEditor(b tuidecl.Build) (tui.Component, []string, error) {
	d, err := tuidecl.ReadEditor(b)
	if err != nil {
		return nil, nil, err
	}
	opts := []widget.EditorOption{widget.WithCore(d.CoreOptions()...), widget.WithWrap(wrapMode(d.Wrap))}
	if d.Renderer != nil {
		if f, ok := n.renderers[d.Renderer.RendererKind()]; ok {
			if r := f(d.Renderer); r != nil {
				opts = append(opts, widget.WithRenderer(r))
			}
		}
	}
	if d.Document != nil {
		if f, ok := n.documents[d.Document.DocumentKind()]; ok {
			if v := f(d.Document); v != nil {
				opts = append(opts, widget.WithDocumentView(v))
			}
		}
	}
	e := widget.NewEditor(opts...)
	d.Attach(e.Core())
	return e, d.Consumed, nil
}

// wrapMode is the QML wrap property as a WrapMode: true wraps long lines at the editor's width,
// false keeps them on one row and scrolls sideways (the default, as tui's Editor's).
func wrapMode(wrap bool) core.WrapMode {
	if wrap {
		return core.WrapSoft
	}
	return core.WrapNone
}

// editorSetters are the Editor's runtime properties on gui's Editor: tui's Editor's, behaviour and
// view, set through the capabilities gui's Editor has (tuidecl.EditorSetters, EditorViewSetters).
// The contract is tui's Editor's, property for property.
func editorSetters() map[string]tuidecl.Setter {
	s := tuidecl.EditorSetters()
	maps.Copy(s, tuidecl.EditorViewSetters())
	return s
}

// gui's Editor has the view capabilities EditorViewSetters sets.
var (
	_ editor.ViewChooser                    = (*widget.Editor)(nil)
	_ editor.LineNumberer                   = (*widget.Editor)(nil)
	_ editor.MarkShower                     = (*widget.Editor)(nil)
	_ editor.Placer                         = (*widget.Editor)(nil)
	_ editor.Ruler                          = (*widget.Editor)(nil)
	_ editor.Wrapper                        = (*widget.Editor)(nil)
	_ editor.CursorColorer                  = (*widget.Editor)(nil)
	_ editor.ContextMenuEnabler             = (*widget.Editor)(nil)
	_ interface{ SetRenderedEnabled(bool) } = (*widget.Editor)(nil)
)

// restyleEditor puts the palette's text on base under the Editor: the cells its view takes its
// colours from. An empty palette is the terminal theme's default, golib's own look.
func restyleEditor(c tui.Component, p tuidecl.Palette) {
	if e, ok := c.(*widget.Editor); ok {
		e.SetPageStyle(p.Look(tuidecl.RoleBase, tuidecl.RoleText))
	}
}

// restyleMergeView gives a window's MergeView its marks in the palette's diff roles, and its native
// panes the Editor's page look.
func restyleMergeView(c tui.Component, p tuidecl.Palette) {
	v, ok := tuidecl.MergeViewOf(c)
	if !ok {
		return
	}
	tuidecl.RestyleMergeViewMarks(v, p)
	l, res, r := v.Panes()
	for _, pane := range []mergeview.Pane{l, res, r} {
		restyleEditor(pane, p)
	}
}

// restyleEditorTabs gives its title bar's tabs TerminalTabs's looks in the palette the Editor
// inherits: the window's colours, not the ones it sets for its text. A role nothing above the
// Editor sets is the Editor's own: an Editor styled alone keeps its tabs in its palette.
func restyleEditorTabs(c tui.Component, inherited, eff tuidecl.Palette) {
	if e, ok := c.(*widget.Editor); ok {
		e.Tabs().SetStyles(stripLook(inherited, eff, tuidecl.RoleWindow, tuidecl.RoleWindowText),
			stripLook(inherited, eff, tuidecl.RoleButton, tuidecl.RoleButtonText),
			stripLook(inherited, eff, tuidecl.RoleHighlight, tuidecl.RoleHighlightedText))
	}
}

// stripLook is a background and a foreground role as one style, each from the inherited palette,
// or the effective one where nothing above sets it.
func stripLook(inherited, eff tuidecl.Palette, bg, fg tuidecl.Role) style.Style {
	st := style.New()
	if c, ok := stripColor(inherited, eff, bg); ok {
		st = st.Background(c)
	}
	if c, ok := stripColor(inherited, eff, fg); ok {
		st = st.Foreground(c)
	}
	return st
}

func stripColor(inherited, eff tuidecl.Palette, r tuidecl.Role) (style.Color, bool) {
	if c, ok := inherited.Color(r); ok {
		return c, true
	}
	return eff.Color(r)
}
