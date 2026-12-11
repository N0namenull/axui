//go:build ui && keenproxy_micro

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist-micro
var dist embed.FS

// FS serves the micro frontend bundle produced in web/dist-micro by make web-micro.
func FS() fs.FS {
	sub, _ := fs.Sub(dist, "dist-micro")
	return sub
}
