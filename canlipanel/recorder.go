package canlipanel

import "github.com/miekg/dns"

// recorder, gercek ResponseWriter'i sarmalayip yazilan cevabin
// kopyasini tutar -- ayni desen querylog/querylog.go'da (recorder).
type recorder struct {
	dns.ResponseWriter
	msg *dns.Msg
}

func (rc *recorder) WriteMsg(m *dns.Msg) error {
	rc.msg = m
	return rc.ResponseWriter.WriteMsg(m)
}
