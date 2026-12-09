package latchkey

import (
	"slices"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// present reports whether the field at p is set in m: present for a field
// with explicit presence, even at its zero value, and not empty otherwise,
// as protoreflect.Message.Has reports it. A message on the way that is not
// set reads as empty, so the field is unset.
func (p *fieldPath) present(m protoreflect.Message) bool {
	last := len(p.steps) - 1
	for _, s := range p.steps[:last] {
		m = m.Get(s.field).Message()
	}
	return m.Has(p.steps[last].field)
}

// listed reports whether p crosses a list with [].
func (p *fieldPath) listed() bool {
	return slices.ContainsFunc(p.steps, func(s pathStep) bool { return s.each })
}

// values reads every string at p in m, one per element where the path
// crosses a list with []. A message on the way that is not set yields "".
func (p *fieldPath) values(m protoreflect.Message) []string {
	var out []string
	p.collect(m, 0, &out)
	return out
}

func (p *fieldPath) collect(m protoreflect.Message, i int, out *[]string) {
	s := p.steps[i]
	last := i == len(p.steps)-1
	if !s.each {
		if last {
			*out = append(*out, m.Get(s.field).String())
		} else {
			p.collect(m.Get(s.field).Message(), i+1, out)
		}
		return
	}
	list := m.Get(s.field).List()
	for j := range list.Len() {
		if last {
			*out = append(*out, list.Get(j).String())
		} else {
			p.collect(list.Get(j).Message(), i+1, out)
		}
	}
}
