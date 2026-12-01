// Copyright 2019 fatedier, fatedier@gmail.com
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package proxy

import (
	"fmt"
	"net"
	"reflect"
	"regexp"
	"strconv"
	"sync"

	v1 "github.com/fatedier/frp/pkg/config/v1"
	"github.com/fatedier/frp/server/ports"
)

func init() {
	RegisterProxyFactory(reflect.TypeFor[*v1.TCPProxyConfig](), NewTCPProxy)
}

type TCPProxy struct {
	*BaseProxy
	cfg *v1.TCPProxyConfig

	realBindPort int
	releasePort  sync.Once
}

func NewTCPProxy(baseProxy *BaseProxy) Proxy {
	unwrapped, ok := baseProxy.GetConfigurer().(*v1.TCPProxyConfig)
	if !ok {
		return nil
	}
	baseProxy.usedPortsNum = 1
	return &TCPProxy{
		BaseProxy: baseProxy,
		cfg:       unwrapped,
	}
}

// The device may have an FRP user prefix before the session proxy name.
var knockSSHProxy = regexp.MustCompile(`(^|\.)knock-[a-f0-9]{32}(-web)?$`)

func (pxy *TCPProxy) Run() (remoteAddr string, err error) {
	xl := pxy.xl
	if pxy.cfg.LoadBalancer.Group != "" {
		l, realBindPort, errRet := pxy.rc.TCPGroupCtl.Listen(pxy.name, pxy.cfg.LoadBalancer.Group, pxy.cfg.LoadBalancer.GroupKey,
			pxy.serverCfg.ProxyBindAddr, pxy.cfg.RemotePort)
		if errRet != nil {
			err = errRet
			return
		}
		defer func() {
			if err != nil {
				l.Close()
			}
		}()
		pxy.realBindPort = realBindPort
		pxy.listeners = append(pxy.listeners, l)
		xl.Infof("tcp proxy listen port [%d] in group [%s]", pxy.cfg.RemotePort, pxy.cfg.LoadBalancer.Group)
	} else {
		var authorizeSupport func() (bool, error)
		if pxy.cfg.RemotePort == 0 && knockSSHProxy.MatchString(pxy.name) {
			token := pxy.cfg.Metadatas[ports.SupportCredentialMetadata]
			delete(pxy.cfg.Metadatas, ports.SupportCredentialMetadata)
			pxy.realBindPort, err = pxy.rc.TCPPortManager.AcquireSupport(pxy.name, token, 28000, 38000)
			if err == nil && token != "" {
				authorizeSupport = func() (bool, error) {
					return pxy.rc.TCPPortManager.SupportAuthorized(pxy.name, token)
				}
			}
		} else {
			pxy.realBindPort, err = pxy.rc.TCPPortManager.Acquire(pxy.name, pxy.cfg.RemotePort)
		}
		if err != nil {
			return
		}
		defer func() {
			if err != nil {
				pxy.releaseTCPPort()
			}
		}()
		listener, errRet := net.Listen("tcp", net.JoinHostPort(pxy.serverCfg.ProxyBindAddr, strconv.Itoa(pxy.realBindPort)))
		if errRet != nil {
			err = errRet
			return
		}
		if authorizeSupport != nil {
			listener = newSupportListener(listener, authorizeSupport, pxy.releaseTCPPort)
		}
		pxy.listeners = append(pxy.listeners, listener)
		xl.Infof("tcp proxy listen port [%d]", pxy.cfg.RemotePort)
	}

	pxy.cfg.RemotePort = pxy.realBindPort
	remoteAddr = fmt.Sprintf(":%d", pxy.realBindPort)
	pxy.startCommonTCPListenersHandler()
	return
}

func (pxy *TCPProxy) Close() {
	pxy.BaseProxy.Close()
	if pxy.cfg.LoadBalancer.Group == "" {
		pxy.releaseTCPPort()
	}
}

func (pxy *TCPProxy) releaseTCPPort() {
	pxy.releasePort.Do(func() { pxy.rc.TCPPortManager.Release(pxy.realBindPort) })
}
