package decl

import (
	"fmt"

	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/widget/core"
)

// SPLITPANES and TABSTRIP — two widgets that a host feeds from Go.
//
//	TabStrip { id: tabs; visible: App.many }
//	SplitPanes {
//	    id: panes; Layout.fillHeight: true
//	    minimumWidth: 20; minimumHeight: 4
//	    Page { id: one }
//	    Page { id: two }
//	}
//
// SplitPanes declares what it can show; which of it is shown, and where, is the host's: PanesOf(the
// component Program.Find returns).Arrange, with the children's ids as the keys. At first it shows its first
// child. A reload that changes its children builds it anew, and the host arranges it again.
//
// It isn't called Panes, as core's is: that is a type of AutoDoc's plugin cards (names_test.go).

// PanesOf is a declared SplitPanes, for the host to arrange (core.Panes.Arrange). Find it again after a reload.
func PanesOf(c tui.Component) (*core.Panes, bool) {
	p, ok := c.(*core.Panes)
	return p, ok
}

// TabStripOf is a declared TabStrip, for the host to feed. Find it again after a reload.
func TabStripOf(c tui.Component) (*core.TabStrip, bool) {
	s, ok := c.(*core.TabStrip)
	return s, ok
}

func buildPanes(b Build) (tui.Component, []string, error) {
	if len(b.Children) == 0 {
		return nil, nil, fmt.Errorf("a SplitPanes needs at least one child (at %s)", b.Pos)
	}
	panes, seen := make([]core.Pane, len(b.Children)), map[string]bool{}
	for i, c := range b.Children {
		id := ""
		if i < len(b.ChildIDs) {
			id = b.ChildIDs[i]
		}
		if id == "" {
			return nil, nil, fmt.Errorf("a SplitPanes' children have ids, by which its host arranges them: child %d has none (at %s)", i, b.Pos)
		}
		if seen[id] {
			return nil, nil, fmt.Errorf("a SplitPanes' children have distinct ids, %q twice (at %s)", id, b.Pos)
		}
		seen[id] = true
		panes[i] = core.Pane{Key: id, Content: c}
	}
	return core.NewPanes(panes), nil, nil
}

var panesType = Type{
	Name:    "SplitPanes",
	Build:   buildPanes,
	restyle: restylePanes,
	Setters: map[string]Setter{
		// golib's: the least cells of every pane; an arrangement with less room shows one pane alone
		"minimumWidth":  setter("a SplitPanes", cellsOf, (*core.Panes).SetMinimumWidth),
		"minimumHeight": setter("a SplitPanes", cellsOf, (*core.Panes).SetMinimumHeight),
		// golib's: the borders as lines (the default), or blank, between children with frames of their own
		"lines": setter("a SplitPanes", boolOf, (*core.Panes).SetLines),
	},
}

func buildTabStrip(Build) (tui.Component, []string, error) { return core.NewTabStrip(), nil, nil }

var tabStripType = Type{
	Name: "TabStrip", Children: NoChildren().Because("its tabs are the host's (TabStripOf)"),
	Build: buildTabStrip,
	restyle: func(c tui.Component, p palette) {
		c.(*core.TabStrip).SetStyles(p.look(roleWindow, roleWindowText), p.look(roleButton, roleButtonText), p.look(roleHighlight, roleHighlightedText))
	},
}
