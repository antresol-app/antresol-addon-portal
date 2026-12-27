// fakeportal serves a made-up provider library (internal/fakeportal) on the
// loopback, to try the addon without a subscription:
//
//	go run ./tools/fakeportal [-listen 127.0.0.1:8799] [-media <HLS folder>]
//
// It prints the link to paste into the addon's settings. A media folder with
// master.m3u8 (tools/fakeportal/media.sh makes one with ffmpeg) makes the
// titles play.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"

	"github.com/antresol-app/antresol-addon-portal/internal/fakeportal"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8799", "address")
	media := flag.String("media", "", "folder with an HLS master.m3u8")
	flag.Parse()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(fakeportal.Link("http://" + ln.Addr().String()))
	log.Fatal(http.Serve(ln, (&fakeportal.Fake{Media: *media, Parts: true}).Handler()))
}
