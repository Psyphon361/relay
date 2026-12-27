package subtitles

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MaxSubtitleBytes = 10 * 1024 * 1024

var (
	ErrTooLarge    = errors.New("subtitle exceeds size limit")
	ErrUnsupported = errors.New("unsupported subtitle format")

	srtTiming   = regexp.MustCompile(`^[\t ]*\d{2}:\d{2}:\d{2},\d{3}[\t ]+-->[\t ]+\d{2}:\d{2}:\d{2},\d{3}[\t ]*$`)
	srtSequence = regexp.MustCompile(`^[\t ]*\d+[\t ]*$`)
)

// ConvertToWebVTT converts an SRT or VTT subtitle to UTF-8 WebVTT.
func ConvertToWebVTT(r io.Reader, ext string) ([]byte, error) {
	ext = strings.ToLower(ext)
	if ext != ".vtt" && ext != ".srt" {
		return nil, ErrUnsupported
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxSubtitleBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSubtitleBytes {
		return nil, ErrTooLarge
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	content := decodeText(data)
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	if ext == ".vtt" {
		return []byte(ensureVTTHeader(content)), nil
	}

	lines := strings.Split(content, "\n")
	var output strings.Builder
	output.Grow(len(content) + len("WEBVTT\n\n"))
	output.WriteString("WEBVTT\n\n")
	for i, line := range lines {
		if srtSequence.MatchString(line) && i+1 < len(lines) && srtTiming.MatchString(lines[i+1]) {
			continue
		}
		if srtTiming.MatchString(line) {
			line = strings.ReplaceAll(line, ",", ".")
		}
		output.WriteString(line)
		if i+1 < len(lines) {
			output.WriteByte('\n')
		}
	}
	return []byte(output.String()), nil
}

func ensureVTTHeader(content string) string {
	header, rest, _ := strings.Cut(content, "\n")
	if header != "WEBVTT" && !strings.HasPrefix(header, "WEBVTT ") && !strings.HasPrefix(header, "WEBVTT\t") {
		return "WEBVTT\n\n" + content
	}
	// Preserve metadata lines used by HLS and caption exporters.
	headerEnd := len(header)
	for strings.HasPrefix(rest, "X-TIMESTAMP-MAP=") || strings.HasPrefix(rest, "Kind:") || strings.HasPrefix(rest, "Language:") {
		line, remaining, _ := strings.Cut(rest, "\n")
		headerEnd += 1 + len(line)
		rest = remaining
	}
	if strings.HasPrefix(rest, "\n") {
		return content
	}
	return content[:headerEnd] + "\n\n" + rest
}

// decodeText preserves valid UTF-8 and decodes legacy Windows-1252 input,
// including the Latin-1 code points outside its printable extension.
func decodeText(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	const windows1252 = "€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ"
	extension := []rune(windows1252)
	var decoded strings.Builder
	decoded.Grow(len(data))
	for _, b := range data {
		if b >= 0x80 && b <= 0x9f {
			decoded.WriteRune(extension[b-0x80])
		} else {
			decoded.WriteRune(rune(b))
		}
	}
	return decoded.String()
}
