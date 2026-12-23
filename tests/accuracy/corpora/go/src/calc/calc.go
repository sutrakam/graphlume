package calc

type Shape interface {
	Area() int
}

type Base struct{}

func (b Base) Name() string { return "base" }

type Square struct {
	Base
	Side int
}

func (s Square) Area() int { return s.Side * s.Side }

func Double(n int) int { return n * 2 }
