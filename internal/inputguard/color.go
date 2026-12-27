package inputguard

type ColorKind uint8

const (
	ColorPalette ColorKind = iota + 1
	ColorBackground
)

type ColorReply struct {
	Kind    ColorKind
	Index   int
	Hex     string
	R, G, B int
}
