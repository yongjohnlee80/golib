package decl

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/yongjohnlee80/golib/tui"
)

// STYLES, as Qt Quick Controls has them: a set of types that replaces standard types by name, so
// a document writing `Editor { }` gets the style's Editor and the same document runs unchanged
// under any style. One style per Program, as Qt has one per application. A name the style does
// not define stays standard; a NEW type is still added with [Types], where a duplicate name is
// refused.

// Style replaces standard vocabulary types by name, and wraps them.
type Style struct {
	Name  string // for diagnostics: "native"
	Types []Type // each Name must be a standard type's, and that type Replaceable
	// Wrap runs after a standard type's Build, on the component it built: a style that keeps the
	// type's node and its contract and dresses it, as a GUI attaching a native view does. A type
	// read privately may be wrapped, since its node stays the one its reader knows.
	Wrap map[string]func(tui.Component)
}

var (
	// ErrUnknownStyleType is a style type whose name is not a standard type's.
	ErrUnknownStyleType = errors.New("tui/decl: a style type replaces a standard type, and this name is none")
	// ErrStyleTypeNotReplaceable is a style type for a standard type a public Type cannot stand
	// in for: a container that places its children by their attached properties.
	ErrStyleTypeNotReplaceable = errors.New("tui/decl: this standard type cannot be replaced by a style")
)

// WithStyle chooses the Program's style. It cannot be combined with [WithRegistry], which
// replaces the whole vocabulary a style substitutes into.
func WithStyle(s Style) ProgramOption {
	return func(c *programConfig) { c.style = &s }
}

// Replaceable reports whether a style may replace the standard type name. Two kinds may not:
//   - a container whose children are placed by their attached properties (Flex's
//     Layout.fillHeight, say): its Adopt places them into the standard widget, which a style's
//     Build would not make;
//   - a type whose instances another part of the vocabulary reads by its concrete type
//     (readPrivately): a replacement with an equal contract would pass CheckStyle and then
//     break a valid document, since the reader would not recognize it.
func Replaceable(name string) bool {
	if _, private := readPrivately[name]; private {
		return false
	}
	t, ok := stdType(name)
	return ok && t.Adopt == nil
}

// readPrivately are the standard types whose instances another type, the runtime or a host
// accessor reads by their concrete type, and who reads them. A new reader of that kind adds its
// type here; a reader through a capability a style's widget can have (WindowMod's WindowBehavior)
// does not. A style decorates one of these through [Style.Wrap], never by replacing it.
var readPrivately = map[string]string{
	"SyntaxHighlighter": "an Editor takes it as its child (editorChildren)",
	"Tab":               "a TabView takes its pages",
	"Shortcut":          "a Dialog takes its shortcuts",
	"DialogButtonBox":   "a Dialog takes its button box",
	"Dialog":            "the adapter releases an open dialog",
	"FileDialog":        "the adapter releases an open dialog",
	"FolderDialog":      "the adapter releases an open dialog",
	"TableView":         "the adapter refreshes its delegate templates",
	"Window":            "the program reads its root window",
	"Menu":              "a MenuBar, a Menu and the Window take menus as rows (menuRows, arrange)",
	"MenuItem":          "a Menu takes its rows (menuRows)",
	"MenuSeparator":     "a Menu takes its rows (menuRows)",
	"MenuBar":           "the Window arranges it, and the language check reads its mnemonics",
	"TableViewColumn":   "a TableView takes its columns (buildTableView)",
	"Button":            "a DialogButtonBox hands its Buttons to the Dialog's card, which takes *widget.Button",
	"FocusScope":        "it holds Shortcuts (shortcutHolder)",
	"Drawer":            "it holds Shortcuts (shortcutHolder), and the Window reserves its strip",
	"TerminalTabs":      "a host reaches it through TerminalTabsOf",
	"Panes":             "a host reaches it through PanesOf",
	"TabStrip":          "a host reaches it through TabStripOf",
}

// styledTypes is the standard vocabulary with s's types substituted by name, or why s cannot
// be used.
func styledTypes(s Style) ([]Type, error) {
	types := stdTypes()
	at := make(map[string]int, len(types))
	for i, t := range types {
		at[t.Name] = i
	}
	seen := map[string]bool{}
	for _, t := range s.Types {
		i, ok := at[t.Name]
		switch {
		case !ok:
			return nil, fmt.Errorf("%w: style %q, type %q", ErrUnknownStyleType, s.Name, t.Name)
		case types[i].Adopt != nil:
			return nil, fmt.Errorf("%w: style %q, type %q", ErrStyleTypeNotReplaceable, s.Name, t.Name)
		case readPrivately[t.Name] != "":
			return nil, fmt.Errorf("%w: style %q, type %q: %s", ErrStyleTypeNotReplaceable, s.Name, t.Name, readPrivately[t.Name])
		case seen[t.Name]:
			return nil, fmt.Errorf("tui/decl: style %q replaces %q twice", s.Name, t.Name)
		case t.Build == nil:
			return nil, fmt.Errorf("tui/decl: style %q, type %q has no Build", s.Name, t.Name)
		}
		seen[t.Name] = true
		types[i] = t
	}
	for name, wrap := range s.Wrap {
		i, ok := at[name]
		switch {
		case !ok:
			return nil, fmt.Errorf("%w: style %q, wrapped type %q", ErrUnknownStyleType, s.Name, name)
		case wrap == nil:
			return nil, fmt.Errorf("tui/decl: style %q wraps %q with nothing", s.Name, name)
		}
		build := types[i].Build
		types[i].Build = func(b Build) (tui.Component, []string, error) {
			c, consumed, err := build(b)
			if err == nil && c != nil {
				wrap(c)
			}
			return c, consumed, err
		}
	}
	return types, nil
}

// Contract is a type's QML API: what a document can write on it and call on it. Two types with
// equal contracts take the same documents. Every list is sorted.
type Contract struct {
	Ctor, Setters, Methods, Getters []string
	Signals                         map[string][]string // signals declared with parameters
	Enums                           []string            // "Scope.Value"
}

// Contract is t's QML API.
func (t Type) Contract() Contract {
	c := Contract{
		Ctor:    slices.Sorted(slices.Values(t.Ctor)),
		Setters: slices.Sorted(maps.Keys(t.Setters)),
		Methods: slices.Sorted(maps.Keys(t.Methods)),
		Getters: slices.Sorted(maps.Keys(t.Getters)),
		Signals: maps.Clone(t.Signals),
	}
	for _, e := range t.Enums {
		for _, v := range e.Values {
			c.Enums = append(c.Enums, e.enum().value(v))
		}
	}
	slices.Sort(c.Enums)
	return c
}

// StandardContract is the standard type name's QML API, and whether there is such a type.
func StandardContract(name string) (Contract, bool) {
	if t, ok := stdType(name); ok {
		return t.Contract(), true
	}
	return Contract{}, false
}

// StandardType is a copy of the standard type name, for a style to start from: its contract,
// builder, setters, getters, methods and destroy hook. Each of those refuses a component that is not
// the standard widget (an error, or nothing to release), so a style whose Build makes another widget
// gets errors from the copied hooks, never a panic, and supplies its own. The vocabulary's private
// palette and child hooks are left out, since they reach into the standard widget; a style's type
// sets Restyle (and RestyleInherited) for its own. It keeps Children: a style whose Build counts its children another way
// sets Arity{} (unchecked) or its own.
func StandardType(name string) (Type, bool) {
	t, ok := stdType(name)
	if !ok {
		return Type{}, false
	}
	t.restyle, t.restyleInherited, t.Adopt = nil, nil, nil
	t.Setters = maps.Clone(t.Setters)
	t.Methods = maps.Clone(t.Methods)
	t.Getters = maps.Clone(t.Getters)
	t.Signals = maps.Clone(t.Signals)
	t.Ctor = slices.Clone(t.Ctor)
	t.Enums = slices.Clone(t.Enums)
	return t, true
}
