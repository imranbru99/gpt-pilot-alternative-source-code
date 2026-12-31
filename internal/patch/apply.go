package patch

import (
	"errors"
	"slices"
	"strings"
)

// Reasons why a hunk does not go into a file.
var (
	ErrMiss = errors.New("the lines it wants to change are not there any more")
	ErrMany = errors.New("the lines it wants to change occur several times, and not where they were")
	ErrDone = errors.New("the change is in the file already")
	ErrEnd  = errors.New("it was made for the end of the file, and the file goes on now")
)

func fits(ls, part []string, at int) bool {
	return at >= 0 && at+len(part) <= len(ls) && slices.Equal(ls[at:at+len(part)], part)
}

func places(ls, part []string) []int {
	out := []int{}
	for i := 0; i+len(part) <= len(ls) && len(out) < 2; i++ {
		if fits(ls, part, i) {
			out = append(out, i)
		}
	}
	return out
}

// Put applies one hunk to a text. moved is the number of lines that earlier hunks of the same patch added before it.
// The result says at which line it went in, and whether that is another place than expected. It never guesses: if the
// expected lines are missing, or stand in several other places, the text stays as it is.
func Put(text string, h Hunk, moved int) (out string, at int, shifted bool, err error) {
	ls, old, now := Split(text), h.Old(), h.New()
	want := h.OldStart - 1 + moved
	if len(old) == 0 {
		if len(ls) > 0 {
			if strings.Join(now, "") == text {
				return text, 0, false, ErrDone
			}
			return text, 0, false, ErrMiss
		}
		want = 0
	}
	if !fits(ls, old, want) {
		switch ps := places(ls, old); len(ps) {
		case 0:
			if len(now) > 0 && (fits(ls, now, h.OldStart-1+moved) || len(places(ls, now)) == 1) {
				return text, 0, false, ErrDone
			}
			return text, 0, false, ErrMiss
		case 1:
			want, shifted = ps[0], true
		default:
			return text, 0, false, ErrMany
		}
	}
	res := slices.Concat(ls[:want], now, ls[want+len(old):])
	for _, l := range res[:max(0, len(res)-1)] {
		if !strings.HasSuffix(l, "\n") {
			return text, 0, false, ErrEnd
		}
	}
	return strings.Join(res, ""), want + 1, shifted, nil
}

// Adapt gives a hunk the line endings of the file it is for. Text that was pasted into a page has lost them.
func Adapt(text string, h Hunk) Hunk {
	n := strings.Count(text, "\n")
	if n == 0 || strings.Count(text, "\r\n") != n {
		return h
	}
	out := Hunk{h.OldStart, h.NewStart, slices.Clone(h.Lines)}
	for i, l := range out.Lines {
		if strings.HasSuffix(l.Text, "\r\n") {
			return h // it has them already
		}
		if s, ok := strings.CutSuffix(l.Text, "\n"); ok {
			out.Lines[i].Text = s + "\r\n"
		}
	}
	return out
}
