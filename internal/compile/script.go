package compile

import "strings"

// Script returns a shell script that repeats the plan with the given ffmpeg program. The script must be saved one
// directory below the project directory; it changes to that directory before running ffmpeg.
func (p *Plan) Script(ffmpegPath string) string {
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\nset -eu\ncd \"$(dirname \"$0\")/..\"\n")
	sb.WriteString(quote(ffmpegPath))
	for _, a := range p.Args {
		if strings.HasPrefix(a, "-") {
			sb.WriteString(" \\\n  ")
		} else {
			sb.WriteByte(' ')
		}
		sb.WriteString(quote(a))
	}
	sb.WriteByte('\n')
	return sb.String()
}

// quote makes s one word for a POSIX shell.
func quote(s string) string {
	plain := s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:+=,", r))
	}) < 0
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
