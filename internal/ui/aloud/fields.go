package aloud

import "sync"

// fields are the editors that were read, by a weak pointer to each, and what they are
// called.
var fields = fieldNames{numbers: map[any]int{}, names: map[int]string{}}

type fieldNames struct {
	mu      sync.Mutex
	last    int
	numbers map[any]int
	names   map[int]string
}

// fieldsKept is how many are remembered: a window has a few, and they come and go.
const fieldsKept = 512

func (f *fieldNames) number(of any) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.numbers[of]
	if n == 0 {
		if len(f.numbers) >= fieldsKept {
			clear(f.numbers)
			clear(f.names)
		}
		f.last++
		n = f.last
		f.numbers[of] = n
	}
	return n
}

// called is the name of field n, which shows name now. Unless it is sure to be its own,
// as the placeholder of an empty field is, it is what the field was called before.
func (f *fieldNames) called(n int, name string, sure bool) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if sure && name != "" {
		f.names[n] = name
	} else if was := f.names[n]; was != "" {
		return was
	}
	return name
}
