// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcrpc

import (
	"bufio"
	"net"
	"testing"

	"bof/lib/svcmsg"
)

func TestStream(t *testing.T) {
	stop := make(chan bool)
	sock := start(t, &Server{Streams: map[string]func(net.Conn, *Request){
		"WATCH": func(c net.Conn, r *Request) {
			for _, v := range r.Texts("n") {
				c.Write(svcmsg.Encode("EVENT", svcmsg.Msg{{Key: "n", Value: []byte(v)}}))
			}
			<-stop
		}}})
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("PING 0\nWATCH 12\nn 1\n1\nn 1\n2\n"))
	r := bufio.NewReader(conn)
	for _, want := range []string{"OK ", "EVENT 1", "EVENT 2"} {
		if head, m, err := svcmsg.Read(r, 100); err != nil || head+" "+m.Text("n") != want {
			t.Errorf("%s %q %v, want %s", head, m, err, want)
		}
	}
	close(stop)
	if _, _, err := svcmsg.Read(r, 100); err == nil {
		t.Error("still open")
	}
}
