package decl

import "testing"

// takenNames are QML types of programs that build on this package. They are registered beside the standard ones, so a
// standard type of the same name ends such a program at its start.
//
// The list is kept by hand: a program that adds a type adds its name here.
var takenNames = map[string]string{
	"Pane":         "AutoDoc's plugin cards",
	"Panes":        "AutoDoc's plugin cards",
	"Custom":       "AutoDoc's plugin cards",
	"PluginCard":   "AutoDoc",
	"NoteRenderer": "AutoDoc",
	"GlobeMap":     "AutoDoc",
	"CellGlobeMap": "AutoDoc",
	"Mindmap":      "AutoDoc",
	"CellMindmap":  "AutoDoc",
}

func TestNoStandardTypeTakesAProgramsName(t *testing.T) {
	for _, ty := range stdTypes() {
		if who := takenNames[ty.Name]; who != "" {
			t.Errorf("%s is a type of %s", ty.Name, who)
		}
	}
}
