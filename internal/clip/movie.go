package clip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"time"
)

// movie writes H.264 pictures and sound into an MP4 that is whole: its index is in
// front, so it plays before all of it came, and any of it can be jumped to. (Muxer, a
// voice clip's, writes the pieces Chromium's recorder does.)
type movie struct {
	W, H int
	HD   bool // the colours are BT.709's
	Now  func() time.Time

	sound    soundKind
	hasSound bool

	sps, pps []byte
	pics     []picSample
	picAt    []uint64 // in picScale
	snds     []uint32 // sizes
	chunks   []movieChunk
	blocks   [][]byte
	size     int

	held [][]byte // sound waiting for its chunk
}

type picSample struct {
	size uint32
	key  bool
}

// movieChunk is a run of one track's samples.
type movieChunk struct {
	sound bool
	at    int // in the data
	n     int
}

const (
	picScale   = 90000
	movieScale = 1000
	blockSize  = 4 << 20
)

// soundRun is how much sound goes together, between pictures.
const soundRun = Rate / 2

var errNoPictures = errors.New("clip: nothing was recorded")

func (m *movie) write(p []byte) {
	m.size += len(p)
	for len(p) > 0 {
		if n := len(m.blocks); n == 0 || len(m.blocks[n-1]) == cap(m.blocks[n-1]) {
			m.blocks = append(m.blocks, make([]byte, 0, blockSize))
		}
		b := &m.blocks[len(m.blocks)-1]
		n := min(len(p), cap(*b)-len(*b))
		*b = append(*b, p[:n]...)
		p = p[n:]
	}
}

func (m *movie) sample(sound bool, n int) {
	if k := len(m.chunks); k > 0 && m.chunks[k-1].sound == sound {
		m.chunks[k-1].n++
		return
	}
	m.chunks = append(m.chunks, movieChunk{sound: sound, at: m.size - n, n: 1})
}

// picture adds one picture: a whole one in Annex B, as the encoder gives it.
func (m *movie) picture(au []byte, key bool, at time.Duration) {
	var out []byte
	for _, n := range nalUnits(au) {
		switch n[0] & 31 {
		case 7:
			if m.sps == nil {
				m.sps = bytes.Clone(n)
			}
			continue
		case 8:
			if m.pps == nil {
				m.pps = bytes.Clone(n)
			}
			continue
		case 9: // a delimiter says nothing here
			continue
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(n)))
		out = append(out, n...)
	}
	if len(out) == 0 || m.sps == nil || m.pps == nil {
		return
	}
	t := uint64(at.Microseconds()) * picScale / 1e6
	if n := len(m.picAt); n == 0 {
		t = 0 // it is there from the start, however long the capture took to give it
	} else if t <= m.picAt[n-1] {
		t = m.picAt[n-1] + 1
	}
	m.write(out)
	m.sample(false, len(out))
	m.pics, m.picAt = append(m.pics, picSample{uint32(len(out)), key}), append(m.picAt, t)
}

// packet adds one packet of sound.
func (m *movie) packet(p []byte) {
	m.held = append(m.held, p)
	if len(m.held)*m.sound.frame >= soundRun {
		m.flushSound()
	}
}

func (m *movie) flushSound() {
	for _, p := range m.held {
		m.write(p)
		m.sample(true, len(p))
		m.snds = append(m.snds, uint32(len(p)))
	}
	m.held = nil
}

// finish returns the file of a recording that lasted long. The movie's blocks are let go
// as they are copied.
func (m *movie) finish(long time.Duration) ([]byte, error) {
	m.flushSound()
	if len(m.pics) == 0 {
		return nil, errNoPictures
	}
	var w boxWriter
	w.start("ftyp")
	w.fourcc("isom")
	w.u32(512)
	for _, b := range []string{"isom", "iso2", "avc1", "mp41"} {
		w.fourcc(b)
	}
	w.end()
	ftyp := len(w.b)
	m.moov(&w, long, 0)
	head := len(w.b) + 8
	w.b = w.b[:ftyp]
	m.moov(&w, long, head)
	if m.size+head > 1<<32-1 {
		return nil, errors.New("clip: too long for one file")
	}
	out := make([]byte, 0, head+m.size)
	out = append(out, w.b...)
	out = binary.BigEndian.AppendUint32(out, uint32(m.size+8))
	out = append(out, "mdat"...)
	for i, b := range m.blocks {
		out = append(out, b...)
		m.blocks[i] = nil
	}
	m.blocks = nil
	return out, nil
}

func (m *movie) moov(w *boxWriter, long time.Duration, data int) {
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	created := uint32(isoTime(now()))
	// the last picture stays until the end
	end := max(uint64(long.Microseconds())*picScale/1e6, m.picAt[len(m.picAt)-1]+picScale/30)
	ms := func(t uint64) uint32 { return uint32((t*movieScale + picScale/2) / picScale) }
	tracks := uint32(2)
	sndLong, sndMS := uint64(0), uint32(0)
	if m.hasSound && len(m.snds) > 0 {
		tracks = 3
		sndLong = uint64(len(m.snds) * m.sound.frame)
		heard := sndLong - min(sndLong, uint64(m.sound.lead))
		sndMS = min(uint32(heard*movieScale/Rate), ms(end))
	}

	w.start("moov")
	w.startFull("mvhd", 0, 0)
	w.u32(created)
	w.u32(created)
	w.u32(movieScale)
	w.u32(max(ms(end), sndMS))
	w.u32(0x00010000)
	w.u16(0x0100)
	w.u16(0)
	w.u32(0)
	w.u32(0)
	for _, v := range identityMatrix {
		w.u32(v)
	}
	for range 6 {
		w.u32(0)
	}
	w.u32(tracks)
	w.end()

	// the pictures
	w.start("trak")
	m.tkhd(w, created, 1, ms(end), 0, m.W, m.H)
	w.start("edts")
	w.startFull("elst", 0, 0)
	w.u32(1)
	w.u32(ms(end))
	w.u32(0)
	w.u32(0x00010000)
	w.end()
	w.end()
	w.start("mdia")
	mdhd(w, created, picScale, uint32(end))
	hdlr(w, "vide", "VideoHandler")
	w.start("minf")
	w.startFull("vmhd", 1, 0)
	w.u32(0)
	w.u32(0)
	w.end()
	dinf(w)
	w.start("stbl")
	w.startFull("stsd", 0, 0)
	w.u32(1)
	m.avc1(w)
	w.end()
	// how long each is shown
	type run struct{ n, d uint32 }
	var runs []run
	for i, t := range m.picAt {
		next := end
		if i+1 < len(m.picAt) {
			next = m.picAt[i+1]
		}
		d := uint32(next - t)
		if k := len(runs); k > 0 && runs[k-1].d == d {
			runs[k-1].n++
		} else {
			runs = append(runs, run{1, d})
		}
	}
	w.startFull("stts", 0, 0)
	w.u32(uint32(len(runs)))
	for _, r := range runs {
		w.u32(r.n)
		w.u32(r.d)
	}
	w.end()
	var keys []uint32
	for i, p := range m.pics {
		if p.key {
			keys = append(keys, uint32(i+1))
		}
	}
	w.startFull("stss", 0, 0)
	w.u32(uint32(len(keys)))
	for _, k := range keys {
		w.u32(k)
	}
	w.end()
	m.where(w, false, data)
	w.startFull("stsz", 0, 0)
	w.u32(0)
	w.u32(uint32(len(m.pics)))
	for _, p := range m.pics {
		w.u32(p.size)
	}
	w.end()
	w.end() // stbl
	w.end() // minf
	w.end() // mdia
	w.end() // trak

	if tracks == 3 {
		w.start("trak")
		m.tkhd(w, created, 2, sndMS, 0x0100, 0, 0)
		w.start("edts")
		w.startFull("elst", 0, 0)
		w.u32(1)
		w.u32(sndMS)
		w.u32(uint32(m.sound.lead)) // what the encoder begins with isn't heard
		w.u32(0x00010000)
		w.end()
		w.end()
		w.start("mdia")
		mdhd(w, created, Rate, uint32(sndLong))
		hdlr(w, "soun", soundHandlerName)
		w.start("minf")
		w.startFull("smhd", 0, 0)
		w.u32(0)
		w.end()
		dinf(w)
		w.start("stbl")
		w.startFull("stsd", 0, 0)
		w.u32(1)
		m.soundEntry(w)
		w.end()
		w.startFull("stts", 0, 0)
		w.u32(1)
		w.u32(uint32(len(m.snds)))
		w.u32(uint32(m.sound.frame))
		w.end()
		m.where(w, true, data)
		w.startFull("stsz", 0, 0)
		w.u32(0)
		w.u32(uint32(len(m.snds)))
		for _, s := range m.snds {
			w.u32(s)
		}
		w.end()
		w.end() // stbl
		w.end() // minf
		w.end() // mdia
		w.end() // trak
	}
	w.end() // moov
}

// where writes which samples are in which chunk of a track, and where each is.
func (m *movie) where(w *boxWriter, sound bool, data int) {
	type run struct{ first, n uint32 }
	var runs []run
	var at []uint32
	for _, c := range m.chunks {
		if c.sound != sound {
			continue
		}
		at = append(at, uint32(data+c.at))
		if k := len(runs); k == 0 || runs[k-1].n != uint32(c.n) {
			runs = append(runs, run{uint32(len(at)), uint32(c.n)})
		}
	}
	w.startFull("stsc", 0, 0)
	w.u32(uint32(len(runs)))
	for _, r := range runs {
		w.u32(r.first)
		w.u32(r.n)
		w.u32(1)
	}
	w.end()
	w.startFull("stco", 0, 0)
	w.u32(uint32(len(at)))
	for _, v := range at {
		w.u32(v)
	}
	w.end()
}

func (m *movie) tkhd(w *boxWriter, created, id, long uint32, volume uint16, width, height int) {
	w.startFull("tkhd", 3, 0) // enabled, in the movie
	w.u32(created)
	w.u32(created)
	w.u32(id)
	w.u32(0)
	w.u32(long)
	w.u32(0)
	w.u32(0)
	w.u16(0)
	w.u16(0)
	w.u16(volume)
	w.u16(0)
	for _, v := range identityMatrix {
		w.u32(v)
	}
	w.u32(uint32(width) << 16)
	w.u32(uint32(height) << 16)
	w.end()
}

func mdhd(w *boxWriter, created, scale, long uint32) {
	w.startFull("mdhd", 0, 0)
	w.u32(created)
	w.u32(created)
	w.u32(scale)
	w.u32(long)
	w.u16(undefinedLanguageCode)
	w.u16(0)
	w.end()
}

func hdlr(w *boxWriter, kind, name string) {
	w.startFull("hdlr", 0, 0)
	w.u32(0)
	w.fourcc(kind)
	w.u32(0)
	w.u32(0)
	w.u32(0)
	w.str(name)
	w.end()
}

func dinf(w *boxWriter) {
	w.start("dinf")
	w.startFull("dref", 0, 0)
	w.u32(1)
	w.startFull("url ", 1, 0)
	w.end()
	w.end()
	w.end()
}

func (m *movie) avc1(w *boxWriter) {
	w.start("avc1")
	w.u32(0)
	w.u16(0)
	w.u16(1)
	for range 4 {
		w.u32(0)
	}
	w.u16(uint16(m.W))
	w.u16(uint16(m.H))
	w.u32(0x00480000) // 72 dpi
	w.u32(0x00480000)
	w.u32(0)
	w.u16(1)
	for range 8 {
		w.u32(0)
	}
	w.u16(24)
	w.u16(0xffff)
	w.start("avcC")
	w.u8(1)
	w.u8(m.sps[1])
	w.u8(m.sps[2])
	w.u8(m.sps[3])
	w.u8(0xff) // 4-byte lengths
	w.u8(0xe1)
	w.u16(uint16(len(m.sps)))
	w.b = append(w.b, m.sps...)
	w.u8(1)
	w.u16(uint16(len(m.pps)))
	w.b = append(w.b, m.pps...)
	switch m.sps[1] {
	case 100, 110, 122, 144: // what high says besides: 4:2:0, 8 bits
		w.u8(0xfd)
		w.u8(0xf8)
		w.u8(0xf8)
		w.u8(0)
	}
	w.end()
	w.start("colr")
	w.fourcc("nclx")
	matrix := uint16(6) // BT.601's
	if m.HD {
		matrix = 1
	}
	w.u16(1)
	w.u16(1)
	w.u16(matrix)
	w.u8(0) // video levels
	w.end()
	w.end()
}

func (m *movie) soundEntry(w *boxWriter) {
	kind := "Opus"
	if m.sound.aac {
		kind = "mp4a"
	}
	w.start(kind)
	w.u32(0)
	w.u16(0)
	w.u16(1)
	w.u32(0)
	w.u32(0)
	w.u16(1) // one channel
	w.u16(16)
	w.u32(0)
	w.u32(Rate << 16)
	if !m.sound.aac {
		w.start("dOps")
		w.u8(0)
		w.u8(1)
		w.u16(uint16(m.sound.lead))
		w.u32(Rate)
		w.u16(0)
		w.u8(0)
		w.end()
		w.end()
		return
	}
	w.startFull("esds", 0, 0)
	config := []byte{0x11, 0x88} // AAC-LC, 48 kHz, one channel
	w.u8(3)                      // ES_Descriptor
	w.u8(uint8(3 + 2 + 13 + 2 + len(config) + 3))
	w.u16(2)
	w.u8(0)
	w.u8(4) // DecoderConfigDescriptor
	w.u8(uint8(13 + 2 + len(config)))
	w.u8(0x40)
	w.u8(0x15)
	w.u8(0)
	w.u16(0)
	w.u32(videoSoundBps)
	w.u32(videoSoundBps)
	w.u8(5) // DecoderSpecificInfo
	w.u8(uint8(len(config)))
	w.b = append(w.b, config...)
	w.u8(6) // SLConfigDescriptor
	w.u8(1)
	w.u8(2)
	w.end()
	w.end()
}

// nalUnits splits an Annex B picture.
func nalUnits(b []byte) [][]byte {
	var out [][]byte
	start := -1
	for i := 0; i+3 <= len(b); {
		if b[i+2] > 1 {
			i += 3
			continue
		}
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			if start >= 0 {
				out = appendUnit(out, b[start:i])
			}
			start = i + 3
			i += 3
			continue
		}
		i++
	}
	if start >= 0 {
		out = appendUnit(out, b[start:])
	}
	return out
}

func appendUnit(out [][]byte, n []byte) [][]byte {
	for len(n) > 0 && n[len(n)-1] == 0 { // the next one's fourth zero, or padding
		n = n[:len(n)-1]
	}
	if len(n) == 0 {
		return out
	}
	return append(out, n)
}
