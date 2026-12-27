package httpx

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Proxy is a SOCKS5 endpoint. Username/Password are optional.
type Proxy struct {
	Host     string
	Port     int
	Username string
	Password string
	HasAuth  bool
}

func (p *Proxy) Addr() string {
	if p == nil {
		return ""
	}
	return net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
}

func (p *Proxy) String() string {
	if p == nil {
		return ""
	}
	if p.HasAuth {
		return p.Username + ":***@" + p.Addr()
	}
	return p.Addr()
}

// ParseProxy accepts host:port, user:pass@host:port, and socks5:// prefixes.
func ParseProxy(input string) (*Proxy, error) {
	str := strings.TrimSpace(input)
	if str == "" {
		return nil, nil
	}

	lower := strings.ToLower(str)
	switch {
	case strings.HasPrefix(lower, "socks5h://"):
		str = str[len("socks5h://"):]
	case strings.HasPrefix(lower, "socks5://"):
		str = str[len("socks5://"):]
	}

	var username, password string
	hasAuth := false
	if at := strings.LastIndex(str, "@"); at != -1 {
		cred := str[:at]
		str = str[at+1:]
		hasAuth = true
		if ci := strings.Index(cred, ":"); ci == -1 {
			username = cred
		} else {
			username = cred[:ci]
			password = cred[ci+1:]
		}
	}

	host, portStr, err := splitHostPort(str)
	if err != nil {
		return nil, fmt.Errorf("无效代理地址: %s（应为 host:port，可选 user:pass@host:port）", input)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("无效代理地址: %s（应为 host:port，可选 user:pass@host:port）", input)
	}
	return &Proxy{
		Host:     host,
		Port:     port,
		Username: username,
		Password: password,
		HasAuth:  hasAuth,
	}, nil
}

func splitHostPort(str string) (string, string, error) {
	if strings.HasPrefix(str, "[") {
		end := strings.Index(str, "]")
		if end < 0 || end+1 >= len(str) || str[end+1] != ':' {
			return "", "", fmt.Errorf("bad host")
		}
		return str[1:end], str[end+2:], nil
	}
	host, port, err := net.SplitHostPort(str)
	if err != nil {
		return "", "", err
	}
	if host == "" || port == "" {
		return "", "", fmt.Errorf("bad host")
	}
	return host, port, nil
}
