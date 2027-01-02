package tui

// CellPixels is one cell's size in logical (device-independent) pixels. Zero when the backend
// does not know it, as a terminal backend usually does not.
type CellPixels struct{ W, H float32 }

// CellMetrics is an optional Backend capability: the cell's size in pixels, read live. Unlike
// Capabilities it may change while the App runs (a font zoom), and a backend changes it only
// together with a ResizeEvent, so the App lays out and paints again with the new size.
type CellMetrics interface {
	CellPixels() CellPixels
}

// CellPixels is the backend's cell size in logical pixels, or zero. Read it in Layout, Render or
// HandleEvent: it is current for the frame being built.
func (a *App) CellPixels() CellPixels {
	if m := a.caps.metrics; m != nil {
		return m.CellPixels()
	}
	return CellPixels{}
}

// CellPixels is the App's CellPixels.
func (c *Context) CellPixels() CellPixels { return c.app.CellPixels() }

// CellAspecter is an optional Backend capability for one that doesn't know a cell's size in logical
// pixels but knows its shape: a terminal says how many of its own pixels its cells take, and nothing
// of how large one is to the eye. CellAspect is a cell's height over its width, 0 when it isn't known,
// read live as CellMetrics is.
type CellAspecter interface {
	CellAspect() float32
}

// CellAspect is a cell's height over its width, 0 when the backend knows neither its size nor its
// shape. An image that is to fill its cells is made in this shape: a terminal that draws it by its
// cells (Capabilities.PictureCells) keeps its proportions, and leaves a margin for another.
func (a *App) CellAspect() float32 {
	if p := a.CellPixels(); p.W > 0 && p.H > 0 {
		return p.H / p.W
	}
	if s := a.caps.aspect; s != nil {
		return s.CellAspect()
	}
	return 0
}

// CellAspect is the App's CellAspect.
func (c *Context) CellAspect() float32 { return c.app.CellAspect() }

// Capabilities is the backend's, as App.Capabilities: what a widget may lay out for, such as
// NativeViews.
func (c *Context) Capabilities() Capabilities { return c.app.Capabilities() }
