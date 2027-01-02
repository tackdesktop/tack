package listen

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

// The test's own program is the transcriber: it says how much sound it got.
func TestMain(m *testing.M) {
	switch os.Getenv("LISTEN_FAKE") {
	case "":
		os.Exit(m.Run())
	case "old":
		fmt.Println(`{"error":"system"}`)
		os.Exit(1)
	case "stuck":
		time.Sleep(time.Minute)
	case "can":
		fmt.Println(`{"can":true}`)
		return
	case "clip":
		if len(os.Args) != 3 || os.Args[1] != "pt-BR" || os.Args[2] != "voz.m4a" {
			fmt.Println(`{"error":"start"}`)
			return
		}
		fmt.Println(`{"state":"ready","language":"pt-BR"}`)
		fmt.Println(`{"words":[{"text":"Bom","start":0.1,"end":0.4},{"text":" dia.","start":0.4,"end":0.7}]}`)
		fmt.Println(`{"words":[{"text":" Tudo","start":0.9,"end":1.2},{"text":" bem?","start":1.2,"end":1.5}]}`)
		fmt.Println(`{"state":"done"}`)
		return
	case "cut":
		fmt.Println(`{"words":[{"text":"Bom","start":0.1,"end":0.4}]}`)
		return
	case "silent":
		fmt.Println(`{"error":"silent"}`)
		os.Exit(1)
	}
	fmt.Println(`{"state":"ready"}`)
	in, said := bufio.NewReader(os.Stdin), [2]bool{}
	loud := [2]int{}
	for {
		var h [5]byte
		if _, err := io.ReadFull(in, h[:]); err != nil {
			fmt.Printf("{\"ch\":0,\"text\":\"last\",\"final\":true}\n")
			return
		}
		b := make([]byte, binary.LittleEndian.Uint32(h[1:]))
		_, _ = io.ReadFull(in, b)
		for i := 0; i < len(b); i += 2 {
			if binary.LittleEndian.Uint16(b[i:]) == 1000 {
				loud[h[0]]++
			}
		}
		if c := h[0]; loud[c] == 640 && !said[c] {
			said[c] = true
			fmt.Printf("{\"ch\":%d,\"text\":\".\",\"final\":true}\n{\"ch\":%d,\"text\":\"hel\"}\n{\"ch\":%d,\"text\":\"hello\",\"final\":true}\n{\"ch\":%d,\"text\":\"and\"}\n", c, c, c, c)
		}
	}
}

func sound(n int) []int16 {
	s := make([]int16, n)
	for i := range s {
		s[i] = 1000
	}
	return s
}

func TestListener(t *testing.T) {
	t.Setenv("LISTEN_FAKE", "yes")
	lines, ready := make(chan Line, 20), make(chan bool, 1)
	l, err := Start(os.Args[0], "pt-BR", Events{Line: func(x Line) { lines <- x }, Ready: func() { ready <- true }, Failed: func(err error) { t.Error(err) }})
	if err != nil {
		t.Fatal(err)
	}
	<-ready
	for range 2 {
		l.Mine(sound(960))
	}
	for _, want := range []Line{{"0-0", true, "hel", false}, {"0-0", true, "hello", true}, {"0-1", true, "and", false}} {
		if got := <-lines; got != want {
			t.Errorf("%+v, want %+v", got, want)
		}
	}
	for range 2 {
		l.Theirs(sound(1920))
	}
	if got := <-lines; got != (Line{"1-0", false, "hel", false}) {
		t.Errorf("%+v", got)
	}
	l.Close()
	l.Close()
	var end Line
	for len(lines) > 0 {
		end = <-lines
	}
	if end.Text != "last" {
		t.Errorf("the end was lost: %+v", end)
	}
	l.Mine(sound(960)) // after the end: nothing happens
}

func TestListenerFails(t *testing.T) {
	if _, err := Start("", "pt-BR", Events{}); !errors.Is(err, ErrSystem) {
		t.Error(err)
	}
	t.Setenv("LISTEN_FAKE", "old")
	why := make(chan error, 1)
	if _, err := Start(os.Args[0], "pt-BR", Events{Failed: func(err error) { why <- err }}); err != nil {
		t.Fatal(err)
	}
	if err := <-why; !errors.Is(err, ErrSystem) {
		t.Error(err)
	}
	t.Setenv("LISTEN_FAKE", "stuck")
	l, err := Start(os.Args[0], "pt-BR", Events{Failed: func(err error) { t.Error(err) }})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if l.Close(); time.Since(at) > 6*time.Second {
		t.Error("it waited for a stuck transcriber")
	}
}
