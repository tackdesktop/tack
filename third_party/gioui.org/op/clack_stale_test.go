package op

import (
	"image"
	"testing"

	"gioui.org/internal/ops"
)

// transforms counts the transforms o draws.
func transforms(o *Ops) int {
	var r ops.Reader
	r.Reset(&o.Internal)
	n := 0
	for e, ok := r.Decode(); ok; e, ok = r.Decode() {
		if ops.OpType(e.Data[0]) == ops.TypeTransform {
			n++
		}
	}
	return n
}

func looseCalls(t *testing.T) (told *[]bool) {
	was := ops.StrictCalls
	ops.StrictCalls = false
	told = new([]bool)
	OnStaleCall(func(adding bool) { *told = append(*told, adding) })
	t.Cleanup(func() { ops.StrictCalls = was; OnStaleCall(nil) })
	return told
}

// TestClackStaleCall: a recording used after its Ops was reset draws
// nothing, whether it's added late or its Ops is reset after it was added;
// what is around it is drawn.
func TestClackStaleCall(t *testing.T) {
	told := looseCalls(t)
	record := func(o *Ops) CallOp {
		m := Record(o)
		Offset(image.Pt(1, 2)).Push(o).Pop()
		return m.Stop()
	}
	var kept, frame Ops
	c := record(&kept)
	Offset(image.Pt(3, 4)).Push(&frame).Pop()
	c.Add(&frame)
	if n := transforms(&frame); n != 2 || len(*told) != 0 {
		t.Fatalf("a good call: %d transforms, told %v; want 2 and nothing", n, *told)
	}

	// added in time, its Ops reset (and written) before the frame is read
	kept.Reset()
	for range 40 {
		record(&kept)
	}
	Offset(image.Pt(5, 6)).Push(&frame).Pop()
	if n := transforms(&frame); n != 2 || len(*told) != 1 || (*told)[0] {
		t.Errorf("reset after Add: %d transforms, told %v; want the 2 around it and [false]", n, *told)
	}

	// added late, into the very Ops it was recorded in: the window's own,
	// laid out twice in one frame
	*told = nil
	frame.Reset()
	c = record(&frame)
	frame.Reset()
	Offset(image.Pt(7, 8)).Push(&frame).Pop()
	c.Add(&frame)
	Defer(&frame, c)
	if n := transforms(&frame); n != 1 || len(*told) != 2 || !(*told)[0] || !(*told)[1] {
		t.Errorf("added late: %d transforms, told %v; want 1 and [true true]", n, *told)
	}
}

// TestClackStaleWhole: the whole of an Ops that was reset before, as every
// window's is, is drawn, until it is reset again.
func TestClackStaleWhole(t *testing.T) {
	told := looseCalls(t)
	var o, frame Ops
	for range 3 {
		o.Reset()
		Offset(image.Pt(1, 2)).Push(&o).Pop()
	}
	whole := o.Whole()
	whole.Add(&frame)
	if n := transforms(&frame); n != 1 || len(*told) != 0 {
		t.Errorf("%d transforms, told %v; want 1 and nothing", n, *told)
	}
	o.Reset()
	if n := transforms(&frame); n != 0 || len(*told) != 1 {
		t.Errorf("after its Reset: %d transforms, told %v; want none and one", n, *told)
	}
}

// TestClackStaleCallStrict: with StrictCalls the late Add panics.
func TestClackStaleCallStrict(t *testing.T) {
	looseCalls(t)
	ops.StrictCalls = true
	var o Ops
	c := Record(&o).Stop()
	o.Reset()
	defer func() {
		if recover() == nil {
			t.Error("a late Add didn't panic")
		}
	}()
	c.Add(&o)
}
