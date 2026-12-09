package compile

import "strings"

// Script returns a shell script that repeats the plan with the given ffmpeg program. The script must be saved depth
// directories below the project directory; it changes to that directory before running ffmpeg.
func (p *Plan) Script(ffmpegPath string, depth int) string {
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\nset -eu\ncd \"$(dirname \"$0\")" + strings.Repeat("/..", depth) + "\"\n")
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
	if s != "" && strings.IndexFunc(s, needsQuoting) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// needsQuoting reports whether the shell could read r as anything but itself.
func needsQuoting(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	}
	return !strings.ContainsRune("-_./:+=,", r)
}
