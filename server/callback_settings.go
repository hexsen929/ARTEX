package server

import (
	"errors"

	"github.com/hexsen929/openai/config"
	"github.com/hexsen929/openai/tunnel"
)

// callbackAddress is read for each tunnel operation. Existing plans keep the
// callback host they were created with; changing the setting never mutates a
// live resource implicitly.
func (s *Server) callbackAddress() (config.CallbackAddress, error) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return config.CallbackAddress{}, errors.New("回连地址设置数据库尚未就绪")
	}
	return config.ResolveCallbackAddr(s.m.pg)
}

func (m *Manager) CallbackAddress() (config.CallbackAddress, error) {
	if m == nil || m.pg == nil {
		return config.CallbackAddress{}, errors.New("回连地址设置数据库尚未就绪")
	}
	return config.ResolveCallbackAddr(m.pg)
}

func (s *Server) callbackHostForTunnel(adapter string) (string, error) {
	if adapter == tunnel.AdapterSuo5 {
		return "", nil
	}
	return s.callbackHost()
}
