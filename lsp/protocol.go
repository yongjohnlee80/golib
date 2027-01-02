package lsp

import "encoding/json"

// Position is a place in a text as the protocol has it: Character counts in the server's encoding. Doc.Position and
// Doc.Point go between it and a Point.
type Position struct {
	Line      uint32 `json:"line"`
	Character uint32 `json:"character"`
}

// Range is the text from Start up to End.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Location is a place in a file. Path is its path as this system writes it.
type Location struct {
	Path  string
	Range Range
}

type location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

// MarshalJSON writes the path as the protocol's address.
func (l Location) MarshalJSON() ([]byte, error) {
	return json.Marshal(location{PathURI(l.Path), l.Range})
}

// UnmarshalJSON reads the protocol's address as a path.
func (l *Location) UnmarshalJSON(b []byte) error {
	var w location
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	path, err := URIPath(w.URI)
	*l = Location{path, w.Range}
	return err
}

// Severity is how bad a diagnostic is. 0 is for a server that doesn't say.
type Severity int

const (
	SeverityError Severity = iota + 1
	SeverityWarning
	SeverityInformation
	SeverityHint
)

// Diagnostic is what a server has to say about a place in a file.
type Diagnostic struct {
	Range    Range    `json:"range"`
	Severity Severity `json:"severity,omitempty"`
	// Code names the kind: a JSON number or string. CodeText is it as text.
	Code            json.RawMessage `json:"code,omitempty"`
	CodeDescription *struct {
		Href string `json:"href"`
	} `json:"codeDescription,omitempty"`
	Source  string `json:"source,omitempty"`
	Message string `json:"message"`
	// Tags: 1 unused code, 2 deprecated.
	Tags    []int            `json:"tags,omitempty"`
	Related []RelatedMessage `json:"relatedInformation,omitempty"`
	Data    json.RawMessage  `json:"data,omitempty"`
}

// CodeText is the diagnostic's code, "" for none.
func (d Diagnostic) CodeText() string {
	var s string
	if json.Unmarshal(d.Code, &s) == nil {
		return s
	}
	return string(d.Code)
}

// RelatedMessage is another place that a diagnostic speaks of.
type RelatedMessage struct {
	Location Location `json:"location"`
	Message  string   `json:"message"`
}

// FileChange is what happened to a file on the disk.
type FileChange int

const (
	FileCreated FileChange = iota + 1
	FileChanged
	FileDeleted
)

// FileEvent is a file that changed on the disk.
type FileEvent struct {
	Path   string
	Change FileChange
}

// MessageKind is how grave a server's message is: MessageError to MessageDebug.
type MessageKind int

const (
	MessageError MessageKind = iota + 1
	MessageWarning
	MessageInfo
	MessageLog
	MessageDebug
)

// Message is something the server says to the user (Shown), or for its log.
type Message struct {
	Kind  MessageKind
	Text  string
	Shown bool
}

// Progress is how far a piece of the server's work is. Token tells one from another.
type Progress struct {
	Token   string
	Kind    string // "begin", "report", "end"
	Title   string // of a begin
	Message string
	Percent int // -1 when the server doesn't say
}

// ---- what is sent and read here alone ----

type textDocument struct {
	URI     string `json:"uri"`
	Version *int32 `json:"version,omitempty"`
}

type docParams struct {
	TextDocument textDocument `json:"textDocument"`
}

type openParams struct {
	TextDocument struct {
		URI        string `json:"uri"`
		LanguageID string `json:"languageId"`
		Version    int32  `json:"version"`
		Text       string `json:"text"`
	} `json:"textDocument"`
}

type contentChange struct {
	Range *Range `json:"range,omitempty"` // nil: Text is the whole file's
	Text  string `json:"text"`
}

type changeParams struct {
	TextDocument   textDocument    `json:"textDocument"`
	ContentChanges []contentChange `json:"contentChanges"`
}

type saveParams struct {
	TextDocument textDocument `json:"textDocument"`
	Text         *string      `json:"text,omitempty"`
}

type workspaceFolder struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

type obj = map[string]any

// clientCapabilities are what this client can do, and no more: a server sends nothing it isn't told of.
func clientCapabilities() obj {
	return obj{
		"general": obj{"positionEncodings": []string{encodingUTF8, encodingUTF16}},
		"textDocument": obj{
			"synchronization":    obj{"didSave": true},
			"publishDiagnostics": obj{"versionSupport": true, "relatedInformation": true, "codeDescriptionSupport": true, "dataSupport": true, "tagSupport": obj{"valueSet": []int{1, 2}}},
		},
		"workspace": obj{
			"configuration":          true,
			"workspaceFolders":       true,
			"didChangeConfiguration": obj{"dynamicRegistration": true},
			"didChangeWatchedFiles":  obj{"dynamicRegistration": true, "relativePatternSupport": true},
		},
		"window": obj{"workDoneProgress": true},
	}
}

// Kinds of a server's document sync.
const (
	syncNone = iota
	syncFull
	syncIncremental
)

// serverCan is a server's hello, as far as it is used.
type serverCan struct {
	all      map[string]json.RawMessage
	encoding string
	open     bool
	change   int
	save     bool
	saveText bool
}

func readHello(result json.RawMessage) (serverCan, error) {
	var hello struct {
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(result, &hello); err != nil {
		return serverCan{}, err
	}
	can := serverCan{all: hello.Capabilities, encoding: encodingUTF16}
	_ = json.Unmarshal(can.all["positionEncoding"], &can.encoding)
	sync := can.all["textDocumentSync"]
	if json.Unmarshal(sync, &can.change) == nil { // the old form: a kind alone
		can.open = len(sync) > 0 && can.change != syncNone
		return can, nil
	}
	var o struct {
		OpenClose bool            `json:"openClose"`
		Change    int             `json:"change"`
		Save      json.RawMessage `json:"save"`
	}
	_ = json.Unmarshal(sync, &o)
	can.open, can.change = o.OpenClose, o.Change
	if can.save = given(o.Save); can.save {
		var s struct {
			IncludeText bool `json:"includeText"`
		}
		_ = json.Unmarshal(o.Save, &s)
		can.saveText = s.IncludeText
	}
	return can, nil
}

// given is whether an option is there: neither left out, nor null, nor false.
func given(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null" && string(raw) != "false"
}

// options are the names, in a server's hello, of what answers a method: a dot goes into the option.
var options = map[string]string{
	"textDocument/hover":               "hoverProvider",
	"textDocument/definition":          "definitionProvider",
	"textDocument/declaration":         "declarationProvider",
	"textDocument/typeDefinition":      "typeDefinitionProvider",
	"textDocument/implementation":      "implementationProvider",
	"textDocument/references":          "referencesProvider",
	"textDocument/documentHighlight":   "documentHighlightProvider",
	"textDocument/documentSymbol":      "documentSymbolProvider",
	"textDocument/completion":          "completionProvider",
	"completionItem/resolve":           "completionProvider.resolveProvider",
	"textDocument/signatureHelp":       "signatureHelpProvider",
	"textDocument/codeAction":          "codeActionProvider",
	"codeAction/resolve":               "codeActionProvider.resolveProvider",
	"textDocument/codeLens":            "codeLensProvider",
	"textDocument/rename":              "renameProvider",
	"textDocument/prepareRename":       "renameProvider.prepareProvider",
	"textDocument/formatting":          "documentFormattingProvider",
	"textDocument/rangeFormatting":     "documentRangeFormattingProvider",
	"textDocument/foldingRange":        "foldingRangeProvider",
	"textDocument/selectionRange":      "selectionRangeProvider",
	"textDocument/inlayHint":           "inlayHintProvider",
	"textDocument/semanticTokens/full": "semanticTokensProvider.full",
	"textDocument/diagnostic":          "diagnosticProvider",
	"workspace/symbol":                 "workspaceSymbolProvider",
	"workspace/executeCommand":         "executeCommandProvider",
}
