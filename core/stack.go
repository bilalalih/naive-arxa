package core

func NewStack(maxFrames int) Stack {
	return Stack{Frames: nil, MaxFrame: maxFrames}
}

func (s *Stack) Flush() {
	s.Frames = nil
}
