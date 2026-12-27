package httpx

import "testing"

func TestParseProxy(t *testing.T) {
	p, err := ParseProxy("127.0.0.1:1080")
	if err != nil {
		t.Fatal(err)
	}
	if p.Host != "127.0.0.1" || p.Port != 1080 || p.HasAuth {
		t.Fatalf("%+v", p)
	}

	p, err = ParseProxy("socks5://user:p@ss@10.0.0.1:9050")
	if err != nil {
		t.Fatal(err)
	}
	if p.Host != "10.0.0.1" || p.Port != 9050 || p.Username != "user" || p.Password != "p@ss" || !p.HasAuth {
		t.Fatalf("%+v", p)
	}

	p, err = ParseProxy("[::1]:1080")
	if err != nil {
		t.Fatal(err)
	}
	if p.Host != "::1" || p.Port != 1080 {
		t.Fatalf("%+v", p)
	}

	if _, err := ParseProxy("not-a-proxy"); err == nil {
		t.Fatal("expected error")
	}
}
