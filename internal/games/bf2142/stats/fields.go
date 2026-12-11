package stats

// handler is a field's StatsHandlerAttribute.
type handler int

const (
	handleIgnore handler = iota
	handleIncrement
	handleMax
	handleSet
	handleComputed
)

// kind is a field's C# type.
type kind int

const (
	kindInt kind = iota
	kindNullableInt
	kindDouble
	kindNullableDouble
	kindString
)

// field is one stat: its snapshot key (JSON), C# name, handler, the info
// pages that show it and the progress pages/variables it feeds.
type field struct {
	JSON, Name string
	Kind       kind
	Handler    handler
	Const      *float64
	Pages      []string
	Progress   [][2]string
}

func ptr(v float64) *float64 { return &v }
