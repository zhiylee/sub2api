package requestmodel

import "bytes"

func (s *duplicateScanner) observeField(end int, observe func(string, []byte)) {
	top := s.stack[0]
	if !top.object || top.wantKey || top.keyEnd+1 >= end || top.keyEnd-top.keyStart > 256 {
		return
	}
	raw := bytes.TrimSpace(s.body[top.keyEnd+1 : end])
	if len(raw) < 2 || raw[0] != ':' {
		return
	}
	key := s.body[top.keyStart:top.keyEnd]
	if top.keyEscaped {
		key = appendMemberName(nil, key, true, false)
	}
	observe(string(key), raw[1:])
}
