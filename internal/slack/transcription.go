package slack

import "encoding/json"

// Transcription is File.Transcription: what is said in a clip. The lines come only from
// files.info, when asked for (include_transcription).
type Transcription struct {
	Status  string             `json:"status"` // none, processing, complete, failed or fatal
	Locale  string             `json:"locale,omitempty"`
	Preview *TranscriptPreview `json:"preview,omitempty"`
	Lines   []TranscriptLine   `json:"lines,omitempty"`
}

// TranscriptPreview is how it begins, which the message shows.
type TranscriptPreview struct {
	Content string `json:"content"`
	HasMore bool   `json:"has_more"`
}

type TranscriptLine struct {
	StartMS  int    `json:"start_time_ms"`
	EndMS    int    `json:"end_time_ms"`
	Contents string `json:"contents"`
}

// TranscriptionOf is f's; the zero one when it has none.
func TranscriptionOf(f *File) (t Transcription) {
	if f != nil && len(f.Transcription) > 0 {
		_ = json.Unmarshal(f.Transcription, &t)
	}
	return t
}
