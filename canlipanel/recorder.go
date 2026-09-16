package canlipanel

import "github.com/miekg/dns"

type recorder struct {
	dns.ResponseWriter
	msg *dns.Msg
}

func (rc *recorder) WriteMsg(m *dns.Msg) error {
	rc.msg = m
	return rc.ResponseWriter.WriteMsg(m)
}
