package knock

import (
	"crypto/tls"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
)

// BuildVersion is set by the Knock release build, independently of FRP.
var BuildVersion = "development"

func controlTLS() (*tls.Config, error) {
	cert, key := os.Getenv("KNOCK_TLS_CERT_FILE"), os.Getenv("KNOCK_TLS_KEY_FILE")
	if cert == "" && key == "" {
		return nil, nil
	}
	if cert == "" || key == "" {
		return nil, errors.New("configure both Knock TLS certificate and key files")
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, errors.New("cannot load Knock TLS certificate and key")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, nil
}

// Serve exposes only the support API and the developer console on the optional
// listener. The legacy FRP dashboard and API are still registered separately.
func Serve(listener net.Listener, control *http.Server, frontend fs.FS) error {
	if control.TLSConfig == nil {
		return control.Serve(listener)
	}
	mux := http.NewServeMux()
	mux.Handle(basePath, control.Handler)
	mux.Handle(basePath+"/", control.Handler)
	mux.HandleFunc("GET /support/about.json", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"version": BuildVersion, "image": os.Getenv("KNOCK_BUILD_IMAGE"), "developer_can_end": true,
		})
	})
	mux.Handle("GET /support/", http.StripPrefix("/support/", http.FileServerFS(frontend)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/support/#/support", http.StatusFound)
	})
	control.Handler = mux
	return control.ServeTLS(listener, "", "")
}
