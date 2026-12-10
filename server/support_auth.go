package server

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/fatedier/frp/pkg/auth"
	v1 "github.com/fatedier/frp/pkg/config/v1"
	"github.com/fatedier/frp/pkg/msg"
	"github.com/fatedier/frp/server/ports"
)

const supportClientPrefix = "knock-session-"

var supportClientID = regexp.MustCompile("^" + supportClientPrefix + "[0-9a-f]{32}$")

func (svr *Service) authenticateSupport(login *msg.Login) (string, auth.Verifier, []byte, error) {
	unauthorized := errors.New("support session login not authorized")
	path := os.Getenv("KNOCK_RELAY_STATE_FILE")
	if path == "" || login.User != "" || !supportClientID.MatchString(login.ClientID) {
		return "", nil, nil, unauthorized
	}
	now := time.Now()
	if drift := now.Sub(time.Unix(login.Timestamp, 0)); drift > time.Minute || drift < -time.Minute {
		return "", nil, nil, unauthorized
	}
	leases, err := ports.LoadSupportLeases(path, svr.cfg.BindPort, now)
	proxyName := "knock-" + strings.TrimPrefix(login.ClientID, supportClientPrefix)
	lease := leases[proxyName]
	if err != nil || lease.Token == "" {
		return "", nil, nil, unauthorized
	}
	verifier := auth.NewTokenAuth([]v1.AuthScope{v1.AuthScopeHeartBeats, v1.AuthScopeNewWorkConns}, lease.Token)
	return proxyName, verifier, []byte(lease.Token), nil
}
