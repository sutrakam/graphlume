package app

import "accuracy/src/calc"

func Run() int {
	sq := calc.Square{Side: 3}
	return calc.Double(sq.Area())
}

func Name() string {
	return calc.Base{}.Name()
}
