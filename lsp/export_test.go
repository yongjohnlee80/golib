package lsp

// SetLimits sets how long the line to the caller and how many files with diagnostics may be, for a test, until the
// returned function is called.
func SetLimits(told, files int) (undo func()) {
	wasTold, wasFiles := maxTold, maxFiles
	maxTold, maxFiles = told, files
	return func() { maxTold, maxFiles = wasTold, wasFiles }
}
