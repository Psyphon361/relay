package subtitles

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestConvertToWebVTT(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ext   string
		input string
		want  string
	}{
		{
			name:  "SRT cues and CRLF",
			ext:   ".SRT",
			input: "\xef\xbb\xbf1\r\n00:00:01,123 --> 00:00:02,456\r\nHello, world!\r\n123\r\n\r\n2\r\n00:00:03,000 --> 00:00:04,000\r\nGoodbye.\r\n",
			want:  "WEBVTT\n\n00:00:01.123 --> 00:00:02.456\nHello, world!\n123\n\n00:00:03.000 --> 00:00:04.000\nGoodbye.\n",
		},
		{
			name:  "SRT literal text and CR",
			ext:   ".srt",
			input: "7\rA time 00:00:01,123 --> 00:00:02,456 in text\r 8 \r00:00:03,000\t-->\t00:00:04,000\rDialogue, with commas\r9",
			want:  "WEBVTT\n\n7\nA time 00:00:01,123 --> 00:00:02,456 in text\n00:00:03.000\t-->\t00:00:04.000\nDialogue, with commas\n9",
		},
		{
			name:  "VTT preserves cues and header metadata",
			ext:   ".VtT",
			input: "\xef\xbb\xbfWEBVTT captions\r\n\r\n1\r00:00:01.000 --> 00:00:02.000 position:50%\n你好, déjà vu\n",
			want:  "WEBVTT captions\n\n1\n00:00:01.000 --> 00:00:02.000 position:50%\n你好, déjà vu\n",
		},
		{
			name:  "VTT missing header",
			ext:   ".vtt",
			input: "00:00:01.000 --> 00:00:02.000\nText\n",
			want:  "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nText\n",
		},
		{
			name:  "VTT header only",
			ext:   ".vtt",
			input: "WEBVTT",
			want:  "WEBVTT\n\n",
		},
		{
			name:  "VTT header with single newline",
			ext:   ".vtt",
			input: "WEBVTT\n",
			want:  "WEBVTT\n\n",
		},
		{
			name:  "VTT missing separator before cues",
			ext:   ".vtt",
			input: "WEBVTT\n00:00:01.000 --> 00:00:02.000\nText\n",
			want:  "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nText\n",
		},
		{
			name:  "VTT metadata missing separator",
			ext:   ".vtt",
			input: "WEBVTT captions\nKind: captions\nLanguage: en\nX-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0\n1\n00:00:01.000 --> 00:00:02.000\nText\n",
			want:  "WEBVTT captions\nKind: captions\nLanguage: en\nX-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0\n\n1\n00:00:01.000 --> 00:00:02.000\nText\n",
		},
		{
			name:  "VTT preserves existing HLS header",
			ext:   ".vtt",
			input: "WEBVTT\nX-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0\n\n00:00:01.000 --> 00:00:02.000\nText\n",
			want:  "WEBVTT\nX-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0\n\n00:00:01.000 --> 00:00:02.000\nText\n",
		},
		{
			name:  "VTT avoids false header match",
			ext:   ".vtt",
			input: "WEBVTTexample\n",
			want:  "WEBVTT\n\nWEBVTTexample\n",
		},
		{
			name:  "CP1252 and Latin-1",
			ext:   ".srt",
			input: "1\n00:00:00,000 --> 00:00:01,000\n\x93caf\xe9\x94 \x97 \x80 \xa3\n",
			want:  "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\n“café” — € £\n",
		},
		{
			name:  "valid UTF-8",
			ext:   ".srt",
			input: "1\n00:00:00,000 --> 00:00:01,000\nहिन्दी, 中文, café, 😀",
			want:  "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nहिन्दी, 中文, café, 😀",
		},
		{
			name:  "empty SRT",
			ext:   ".srt",
			input: "",
			want:  "WEBVTT\n\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ConvertToWebVTT(strings.NewReader(tc.input), tc.ext)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want || !utf8.Valid(got) {
				t.Errorf("conversion = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConvertSizeLimit(t *testing.T) {
	const header = "WEBVTT\n\n"
	input := header + strings.Repeat("a", MaxSubtitleBytes-len(header))
	got, err := ConvertToWebVTT(strings.NewReader(input), ".vtt")
	if err != nil || string(got) != input {
		t.Fatalf("conversion at limit returned %d bytes, error %v", len(got), err)
	}
	reader := strings.NewReader(input + "ab")
	got, err = ConvertToWebVTT(reader, ".vtt")
	if !errors.Is(err, ErrTooLarge) || got != nil || reader.Len() != 1 {
		t.Fatalf("oversized conversion returned %d bytes, error %v, unread %d bytes", len(got), err, reader.Len())
	}
}

func TestConvertLongSRTLine(t *testing.T) {
	line := strings.Repeat("x", 128*1024)
	got, err := ConvertToWebVTT(strings.NewReader("1\n00:00:01,000 --> 00:00:02,000\n"+line), ".srt")
	if err != nil || string(got) != "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n"+line {
		t.Fatalf("long cue conversion returned %d bytes, error %v", len(got), err)
	}
}

func TestConvertUnsupported(t *testing.T) {
	for _, ext := range []string{".ass", ".txt", "srt", ""} {
		got, err := ConvertToWebVTT(strings.NewReader("text"), ext)
		if !errors.Is(err, ErrUnsupported) || got != nil {
			t.Errorf("format %q conversion returned %d bytes, error %v", ext, len(got), err)
		}
	}
}

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

func TestConvertReadError(t *testing.T) {
	want := errors.New("read failed")
	got, err := ConvertToWebVTT(errorReader{want}, ".srt")
	if !errors.Is(err, want) || got != nil {
		t.Fatalf("conversion returned %d bytes, error %v, want %v", len(got), err, want)
	}
}
