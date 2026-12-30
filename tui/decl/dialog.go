package decl

import (
	"fmt"

	"github.com/yongjohnlee80/golib/highlight"
	"github.com/yongjohnlee80/golib/parse/qml"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/keymap"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/files"
)

// DIALOGS — Qt Quick Controls' Dialog, over golib's Modal.
//
//	Dialog {
//	    id: quitDialog
//	    title: "Quit"
//	    standardButtons: Dialog.Yes | Dialog.No
//	    onAccepted: App.quit()
//	    Text { text: "Are you sure to quit?" }
//	}
//	MenuItem { text: "E&xit"; onTriggered: quitDialog.open() }
//
// THE DIALOG OWNS ITS WHOLE LIFECYCLE. It opens when a handler calls open(),
// and it closes itself: on its buttons, on their mnemonics, and on Escape. A
// document writes what an ANSWER does — onAccepted, onRejected — and nothing
// about how the dialog goes away, because that is the same in every dialog and
// a consumer writing it is a consumer who can get it wrong.
//
// The Modal answers for every button by its role (widget ANSWERS); here each
// way out becomes Qt's signals, in one place (dismissed):
//
//	an accepting button (Ok, Save, Yes)      accepted, then closed
//	a rejecting button, or Escape            rejected, then closed
//	a DestructiveRole button (Discard)       closed only — nobody answered
//	close() from a handler                   closed only — nobody answered
//
// Opening raises `opened`, as Qt's Popup does: a prompt clearing its field.
//
// Its look is the card golib draws — the title in the frame, the message, a
// rule, the buttons, and an optional `helpText` under them — coloured through
// the palette roles like every other widget. With no buttons, the rule
// separates the message from the help line. It is as wide as its content,
// unless `width` — Qt's Popup.width, in cells — says otherwise: a dialog
// holding a TextField, which fills whatever it is given.

// standardButton is one of a dialog's buttons: Qt's name and flag for one of Qt's standard
// buttons, the catalog message that labels it (its mnemonic marked there), and whether
// choosing it accepts.
type standardButton struct {
	name   string
	bit    int64
	msg    tui.Message
	accept bool
}

// qtButton is one of Qt's standard buttons, labelled and given its answer by golib's own
// standard button, so a QML dialog and a Go one read and answer alike in every language.
func qtButton(name string, bit int64, std core.StandardButton) standardButton {
	return standardButton{name: name, bit: bit, msg: std.Message(), accept: std.Role() == core.ButtonRoleAccept}
}

// dialogStandardButtons are Qt's, with Qt's flag values, in the order they are
// laid out: the affirmative first, as the question is read.
var dialogStandardButtons = []standardButton{
	qtButton("Ok", 0x00000400, core.StandardOk),
	qtButton("Save", 0x00000800, core.StandardSave),
	qtButton("Yes", 0x00004000, core.StandardYes),
	qtButton("No", 0x00010000, core.StandardNo),
	qtButton("Cancel", 0x00400000, core.StandardCancel),
	qtButton("Close", 0x00200000, core.StandardClose),
}

// dialogButtons is the flag set a document combines: `Dialog.Yes | Dialog.No`.
var dialogButtons = func() flagSet {
	f := flagSet{singleton: "Dialog", values: map[string]int64{}}
	for _, b := range dialogStandardButtons {
		f.values[b.name] = b.bit
	}
	return f
}()

// dialogNode is the component a Dialog or FileDialog declaration builds. It
// takes no place in the layout: its Window gives it the overlay host, and it
// opens there.
type dialogNode struct {
	modal *core.Modal
	host  *core.OverlayHost
	// afterClose is the Window's, run once the dialog has gone: the keyboard
	// goes back to where the document says it lives.
	afterClose func()
	hooks      dialogHooks
	// chooser is a FileDialog's body, nil for a Dialog; selected is the file it
	// starts from, as its selectedFile says.
	chooser  files.FileChooser
	selected string
	// folder is a FileDialog's or FolderDialog's currentFolder as last set, so a
	// source set after it lists it in the new source too
	folder string
	// highlighters are the adapter's definitions: a FileDialog's preview
	// highlights a file by its name with them.
	highlighters *highlight.Catalog

	accepted                 func(args ...qml.SpecValue)
	opened, rejected, closed func()

	// shortcuts and keyScope are the dialog's keys, as its spec gave them: for the scope check and
	// App.KeyBindings.
	shortcuts []*shortcutNode
	keyScope  keymap.Scope
}

// dialogHooks are what a KIND of dialog adds to the one lifecycle every dialog
// shares. Each is optional; a plain Dialog uses none.
type dialogHooks struct {
	// gate says whether an accepting button may accept NOW. A file dialog's
	// Open on a folder opens the folder instead, and stays.
	gate func() bool
	// opened runs once the dialog is up — to put the keyboard in the right
	// place inside it, say.
	opened func()
	// acceptArgs are the parameters `accepted` is raised with.
	acceptArgs func() []qml.SpecValue
}

func (*dialogNode) Init(*tui.Context)               {}
func (*dialogNode) Layout(tui.Constraints) tui.Size { return tui.Size{} }

// onScreen is the dialog as it is on screen: its modal, while it is open.
func (d *dialogNode) onScreen() tui.Component { return d.modal }
func (*dialogNode) Render(tui.Surface)        {}

func (d *dialogNode) heldShortcuts() (keymap.Scope, []*shortcutNode) { return d.keyScope, d.shortcuts }
func (*dialogNode) HandleEvent(tui.Event) bool                       { return false }

var errDialogOutsideWindow error = outsideWindow{"a Dialog"}

// SetOverlay implements [Overlaid]: the Window's host, and what the Window
// runs once the dialog has closed.
func (d *dialogNode) SetOverlay(host *core.OverlayHost, afterClose func()) {
	d.host, d.afterClose = host, afterClose
}

var _ Overlaid = (*dialogNode)(nil)

// releaseDialog closes a dialog whose node is going away — a reload dropped
// it while it was open. Its modal lives on the overlay host, not in the node,
// so forgetting the node alone left it on screen, trapping the keyboard, with
// no id left to close it by. Closed programmatically: the document removed
// the question, and nobody answered it. No signal is raised: the handlers go
// with the node, and a tree being torn down refuses one as an error, so a
// program ended with a dialog open would have failed.
func releaseDialog(c tui.Component) {
	if d, ok := c.(*dialogNode); ok && d.modal.IsOpen() {
		d.closed = func() {}
		d.modal.Dismiss(core.DismissProgrammatic)
	}
}

// open shows the dialog. Opening an open dialog is not an error: a menu row
// pressed twice asked the same question twice.
func (d *dialogNode) open() error {
	if d.host == nil {
		return errDialogOutsideWindow
	}
	if d.modal.IsOpen() {
		return nil
	}
	if err := d.modal.Open(d.host); err != nil {
		return err
	}
	if d.hooks.opened != nil {
		d.hooks.opened()
	}
	d.opened()
	return nil
}

// setTitle is Dialog.title's setter.
func (d *dialogNode) setTitle(s string) { d.modal.SetTitle(s) }

// setTitleMessage is Dialog.title's setter for qsTrId: the title in the App's language.
func (d *dialogNode) setTitleMessage(m tui.Message) { d.modal.SetTitleMessage(m) }

// setHelp is Dialog.helpText's setter: the help line under the body, with the
// rule that separates them when the dialog has no buttons to.
func (d *dialogNode) setHelp(s string) {
	d.modal.SetFooter(s)
	if len(d.modal.Buttons()) == 0 {
		d.modal.SetRule(s != "")
	}
}

// setHelpMessage is setHelp for qsTrId: the help line in the App's language.
func (d *dialogNode) setHelpMessage(m tui.Message) {
	d.modal.SetFooterMessage(m)
	if len(d.modal.Buttons()) == 0 {
		d.modal.SetRule(true)
	}
}

// close hides the dialog without answering it.
func (d *dialogNode) close() error {
	d.modal.Dismiss(core.DismissProgrammatic)
	return nil
}

// accept closes the dialog with the affirmative answer.
func (d *dialogNode) accept() { d.modal.Dismiss(core.DismissAccept) }

// dismissed is the ONE place a way out becomes a signal. The Modal dismissed
// with its answer — a button's role, or Escape — and close() with none; a
// Destructive answer (DismissDiscard) is closed only, as close() is.
func (d *dialogNode) dismissed(reason core.DismissReason) {
	switch reason {
	case core.DismissAccept:
		var args []qml.SpecValue
		if d.hooks.acceptArgs != nil {
			args = d.hooks.acceptArgs()
		}
		d.accepted(args...)
	case core.DismissCancel, core.DismissEscape:
		d.rejected()
	}
	d.closed()
	if d.afterClose != nil {
		d.afterClose()
	}
}

// dialogSpec is everything one dialog is built from, whatever kind it is.
type dialogSpec struct {
	body                              tui.Component
	title, help                       UIText
	dim                               bool
	closeOnQ                          bool
	width                             int
	maxWidthPercent, maxHeightPercent int
	align                             core.ButtonAlign
	// buttons are laid out in this order; the one at defaultAt is the one
	// Enter answers with, -1 for none (a Dialog's defaultButton).
	buttons   []standardButton
	defaultAt int
	// shortcuts are the dialog's own keys, live while it is open.
	shortcuts []*shortcutNode
	// keyScope is the key-map scope of its keyId Shortcuts.
	keyScope keymap.Scope
	// box is its DialogButtonBox, nil for standardButtons.
	box   *buttonBoxNode
	hooks dialogHooks
}

// newDialog is the ONE construction of a dialog: its buttons and what each
// does, its card, and its lifecycle. Dialog and FileDialog differ only in the
// spec they hand it, so a way out cannot behave differently in one of them.
func newDialog(b Build, s dialogSpec) *dialogNode {
	d := &dialogNode{
		// A Window hands its dialogs its own host when it arranges them;
		// until then — and outside any Window — the adapter's, if it has one.
		host:     b.Overlay,
		hooks:    s.hooks,
		accepted: b.EmitterWith("accepted"),
		opened:   b.Emitter("opened"),
		rejected: b.Emitter("rejected"),
		closed:   b.Emitter("closed"),
	}
	// DECLARATIONS ONLY: each button says what it means — Qt's roles — and the
	// Modal answers for it (widget ANSWERS). A focused button answers Enter
	// itself; when another control leaves Enter unclaimed, the dialog answers
	// with only the button `defaultButton` names. A box's buttons carry their
	// roles and no implicit default.
	buttons := make([]*core.Button, 0, len(s.buttons))
	for i, sb := range s.buttons {
		role := core.ButtonRoleReject
		if sb.accept {
			role = core.ButtonRoleAccept
		}
		// Labelled by its message: the label and its mnemonic follow the App's language.
		opts := []core.ButtonOption{core.WithRole(role), core.WithLabelMessage(sb.msg),
			core.WithDefault(i == s.defaultAt)}
		buttons = append(buttons, core.NewButton("", opts...))
	}
	if s.box != nil {
		buttons = append(buttons, s.box.buttons...)
	}
	opts := []core.ModalOption{
		core.WithModalTitle(s.title.Plain),
		core.WithButtons(buttons...),
		core.WithModalRule(len(buttons) > 0 || !s.help.Empty()),
		core.WithModalWidth(s.width),
		core.WithModalMaxSizePercent(s.maxWidthPercent, s.maxHeightPercent),
		core.WithScrim(s.dim),
		core.WithButtonAlign(s.align),
		core.WithOnDismiss(d.dismissed),
	}
	if s.closeOnQ {
		opts = append(opts, core.WithModalDismissKeys('q'))
	}
	if s.help.Plain != "" {
		opts = append(opts, core.WithModalFooter(s.help.Plain))
	}
	if s.title.IsMessage() {
		opts = append(opts, core.WithModalTitleMessage(s.title.Message))
	}
	if s.hooks.gate != nil {
		opts = append(opts, core.WithAcceptGate(s.hooks.gate))
	}
	d.shortcuts, d.keyScope = s.shortcuts, s.keyScope
	if len(s.shortcuts) > 0 {
		shortcuts, scope := s.shortcuts, s.keyScope
		opts = append(opts, core.WithModalKeys(func(k tui.KeyEvent) bool {
			return fireShortcut(d.modal.Context(), scope, shortcuts, k)
		}), core.WithModalKeyBinder(func(m *keymap.Map) []keymap.Binding {
			return shortcutBindings(m, scope, shortcuts)
		}))
	}
	d.modal = core.NewModal(s.body, opts...)
	if s.help.IsMessage() {
		d.modal.SetFooterMessage(s.help.Message)
	}
	return d
}

func buildDialog(b Build) (tui.Component, []string, error) {
	body, shortcuts, box, err := dialogChildren(b)
	if err != nil {
		return nil, nil, err
	}
	s := dialogSpec{body: body, dim: true, align: core.ButtonsCenter, shortcuts: shortcuts, box: box, defaultAt: -1}
	var flags, defaultFlag int64
	consumed, err := b.ReadProps(map[string]field{
		"title":            into(&s.title, textOf),
		"helpText":         into(&s.help, textOf),
		"dim":              into(&s.dim, boolOf),
		"closeOnQ":         into(&s.closeOnQ, boolOf),
		"width":            into(&s.width, cellsOf),
		"maxWidthPercent":  into(&s.maxWidthPercent, cellsOf),
		"maxHeightPercent": into(&s.maxHeightPercent, cellsOf),
		"standardButtons":  into(&flags, dialogButtons.read),
		"defaultButton":    into(&defaultFlag, dialogButtons.read),
		"keyScope":         into(&s.keyScope, scopeOf),
	})
	if err != nil {
		return nil, nil, err
	}
	if s.maxWidthPercent > 100 || s.maxHeightPercent > 100 {
		return nil, nil, fmt.Errorf("Dialog maxWidthPercent and maxHeightPercent must be at most 100 (at %s)", b.Pos)
	}
	// ONE button, and one of this dialog's: Enter's answer is stated, never
	// inferred, so a name that is not there — or two — is refused rather than
	// read as "none" or "the first".
	if defaultFlag != 0 && (defaultFlag&(defaultFlag-1) != 0 || flags&defaultFlag == 0) {
		return nil, nil, fmt.Errorf("defaultButton names one of the Dialog's standardButtons (at %s)", b.Pos)
	}
	for _, sb := range dialogStandardButtons {
		if flags&sb.bit != 0 {
			if sb.bit == defaultFlag {
				s.defaultAt = len(s.buttons)
			}
			s.buttons = append(s.buttons, sb)
		}
	}
	if s.box != nil && len(s.buttons) > 0 {
		return nil, nil, fmt.Errorf("a Dialog answers with standardButtons or a DialogButtonBox, not both (at %s)", b.Pos)
	}
	return newDialog(b, s), consumed, nil
}

// dialogChildren takes a Dialog's children: exactly one CONTENT item, and any
// number of Shortcuts — Qt's non-visual children, here keys that are live while
// the dialog is open and the controls in it leave them.
func dialogChildren(b Build) (tui.Component, []*shortcutNode, *buttonBoxNode, error) {
	var body tui.Component
	var box *buttonBoxNode
	n := 0
	shortcuts, rest := splitShortcuts(b.Children)
	for _, c := range rest {
		if bb, ok := c.(*buttonBoxNode); ok {
			if box != nil {
				return nil, nil, nil, fmt.Errorf("a Dialog holds one DialogButtonBox (at %s)", b.Pos)
			}
			box = bb
			continue
		}
		body = c
		n++
	}
	if n != 1 {
		return nil, nil, nil, fmt.Errorf("Dialog needs exactly 1 child, its content, got %d, besides its Shortcuts "+
			"and DialogButtonBox (at %s)", n, b.Pos)
	}
	return body, shortcuts, box, nil
}

// dialogType is the Dialog type.
var dialogType = Type{Name: "Dialog", Build: buildDialog,
	Ctor:    []string{"title", "helpText", "dim", "width", "standardButtons", "defaultButton", "keyScope", "closeOnQ", "maxWidthPercent", "maxHeightPercent"},
	restyle: restyleDialog,
	Setters: map[string]Setter{
		"title":    textSetter("a Dialog", (*dialogNode).setTitle, (*dialogNode).setTitleMessage),
		"helpText": textSetter("a Dialog", (*dialogNode).setHelp, (*dialogNode).setHelpMessage),
	},
	Methods:   dialogMethods,
	Destroyed: releaseDialog}
