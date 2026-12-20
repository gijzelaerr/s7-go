package oracle

import (
	"unicode/utf8"

	"github.com/gijzelaerr/s7-go/tag"
)

func utf8Text(h string) (string, bool) {
	b, ok := unhex(h)
	if !ok || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

func init() {
	register("tag", func(a []string) string {
		if len(a) != 2 {
			return reject
		}
		s, ok := utf8Text(a[1])
		if !ok {
			return reject
		}
		d, t, err := tag.ParseDialect(s, a[0] == "1")
		if err != nil {
			return reject
		}
		return accept(d.String(), t.Area.String(), itoa(t.DB), itoa(t.Offset), itoa(t.Bit), hx([]byte(t.Datatype)),
			itoa(t.Count), hx([]byte(t.String())))
	})
	register("noderender", func(a []string) string {
		if len(a) != 2 {
			return reject
		}
		s, ok := utf8Text(a[1])
		if !ok {
			return reject
		}
		_, t, err := tag.ParseDialect(s, a[0] == "1")
		if err != nil {
			return reject
		}
		text, ok := t.NodeS7()
		if !ok {
			return reject
		}
		return accept(hx([]byte(text)))
	})
}
