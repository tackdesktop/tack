package input

import (
	"image"

	"gioui.org/f32"
)

// SemanticHit returns the part of n that shows in window, empty for one that is
// scrolled away or cut by what it is in. Where a press in the middle of it doesn't
// reach n, over has all that was drawn over it there and takes presses, the topmost
// first, zero for what isn't in the tree.
func (q *Router) SemanticHit(n SemanticNode, window image.Rectangle) (at image.Rectangle, over []SemanticID) {
	return q.pointer.queue.semanticHit(n, window)
}

func (q *pointerQueue) semanticHit(n SemanticNode, window image.Rectangle) (at image.Rectangle, over []SemanticID) {
	at = window
	for i := n.areaIdx; i != -1; i = q.areas[i].parent {
		at = at.Intersect(q.areas[i].bounds())
	}
	if at.Empty() {
		return image.Rectangle{}, nil
	}
	pos := f32.Pt(float32(at.Min.X+at.Max.X)/2, float32(at.Min.Y+at.Max.Y)/2)
	reached := false
	q.hitTest(pos, func(h *hitNode) bool {
		reached = h.area == n.areaIdx
		return !reached
	})
	if reached {
		return at, nil
	}
	for i := len(q.hitTree) - 1; i >= 0; i-- {
		h := &q.hitTree[i]
		if h.tag == nil || h.pass || h.area <= n.areaIdx {
			continue
		}
		if in, _ := q.hit(h.area, pos); in {
			over = append(over, q.areas[h.area].semantic.id)
		}
	}
	return at, over
}
