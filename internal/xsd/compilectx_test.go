package xsd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// endsAfter is a context that is done from the n-th time on it is asked.
type endsAfter struct {
	context.Context
	left int
}

func (c *endsAfter) Done() <-chan struct{} { return make(chan struct{}) }

func (c *endsAfter) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// TestCompileStops: a compile ends when its context does, wherever it is, and not one
// component later: what one large component takes asks for itself.
func TestCompileStops(t *testing.T) {
	const n = 1500
	list := func(format string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(strings.ReplaceAll(format, "#", fmt.Sprint(i)))
		}
		return b.String()
	}
	for name, src := range map[string]string{
		"types":    list(`<xs:simpleType name="t#"><xs:restriction base="xs:token"/></xs:simpleType>`),
		"elements": list(`<xs:element name="e#" type="xs:string"/>`),
		"literals": `<xs:simpleType name="b"><xs:restriction base="xs:token">` + list(`<xs:enumeration value="v#"/>`) + `</xs:restriction></xs:simpleType>
			<xs:simpleType name="r"><xs:restriction base="b">` + list(`<xs:enumeration value="v#"/>`) + `</xs:restriction></xs:simpleType>`,
		"wildcards": `<xs:complexType name="b"><xs:sequence>` + list(`<xs:any namespace="u#" minOccurs="0" processContents="lax"/>`) + `</xs:sequence></xs:complexType>`,
		"particles": `<xs:complexType name="b"><xs:choice maxOccurs="9">` + list(`<xs:element name="e#"/>`) + `</xs:choice></xs:complexType>
			<xs:complexType name="r"><xs:complexContent><xs:restriction base="b"><xs:choice maxOccurs="9">` + list(`<xs:element name="e#"/>`) + `</xs:choice></xs:restriction></xs:complexContent></xs:complexType>`,
	} {
		for _, v := range []Version{Version10, Version11} {
			docs := []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">` + src + `</xs:schema>`}
			all := &endsAfter{context.Background(), 1 << 30}
			sch, err := CompileContext(all, docs, "", v, nil)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			if sch.interrupt != nil {
				t.Errorf("%s: the schema keeps the context of its compile", name)
			}
			asked := 1<<30 - all.left
			if asked < 5 {
				t.Errorf("%s, version %v: the context is asked %d times", name, v, asked)
			}
			for _, at := range []int{0, asked / 2, asked - 1} {
				ctx := &endsAfter{context.Background(), at}
				if _, err := CompileContext(ctx, docs, "", v, nil); !errors.Is(err, context.Canceled) || ctx.left != -1 {
					t.Errorf("%s, version %v: ended at question %d: %v, asked %d times more", name, v, at, err, -1-ctx.left)
				}
			}
		}
	}
}
