package fakeslack

import (
	"bytes"
	"image"
	"image/png"
	"mime/multipart"
	"testing"
)

// An upload takes the memory it is big, and none once it is forgotten.
func TestUploadBytes(t *testing.T) {
	s, err := Start(Size{Users: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 90, 70))); err != nil {
		t.Fatal(err)
	}
	up := func(id string, data []byte) *UploadedFile {
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		fw, _ := mw.CreateFormFile("file", id)
		_, _ = fw.Write(data)
		mw.Close()
		s.files[id] = &UploadedFile{ID: id}
		s.keepUploadBytes(id, mw.FormDataContentType(), form.Bytes())
		return s.files[id]
	}
	if f := up("F1", make([]byte, 5<<20)); len(f.data) != 5<<20 || cap(f.data) > 5<<20+4096 {
		t.Errorf("%d bytes take %d", len(f.data), cap(f.data))
	}
	f := up("F2", pic.Bytes())
	if len(s.imgs[f.imgPath()]) != pic.Len() {
		t.Error("the picture isn't served")
	}
	if s.Forget("F2"); f.data != nil || len(s.imgs[f.imgPath()]) != 0 {
		t.Error("it is still held")
	}
}
