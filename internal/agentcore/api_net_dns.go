package agentcore

// GET /v1/net/dns?name=&type= — a bounded DNS lookup for one name. The
// resolver answer is diagnostic data: a lookup failure is reported in the
// data's error field with HTTP 200, while an invalid name/type is 422.

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	netDNSDefaultType = "A"
	netDNSTimeout     = 5 * time.Second
)

// NetDNSResult is the data of GET /v1/net/dns.
type NetDNSResult struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Records   []string `json:"records"`
	Error     string   `json:"error,omitempty"`
	ElapsedMS int64    `json:"elapsed_ms"`
}

func (s *APIServer) handleNetDNS(w http.ResponseWriter, r *http.Request, rid string) {
	q := r.URL.Query()
	name := q.Get("name")
	if !validNetHost(name) {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"name is not a valid hostname or IP address", rid)
		return
	}
	typ := normalizeDNSRecordType(q.Get("type"))
	if typ == "" {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"type must be one of A, AAAA, CNAME, MX, TXT, NS", rid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), netDNSTimeout)
	defer cancel()
	started := time.Now()
	records, err := lookupNetDNS(ctx, name, typ)
	res := NetDNSResult{Name: name, Type: typ, Records: records,
		ElapsedMS: time.Since(started).Milliseconds()}
	if err != nil {
		res.Error = err.Error()
	}
	if res.Records == nil {
		res.Records = []string{}
	}
	writeAPIJSON(w, http.StatusOK, envelopeData(res, rid))
}

func normalizeDNSRecordType(raw string) string {
	typ := strings.ToUpper(strings.TrimSpace(raw))
	if typ == "" {
		return netDNSDefaultType
	}
	switch typ {
	case "A", "AAAA", "CNAME", "MX", "TXT", "NS":
		return typ
	default:
		return ""
	}
}

func lookupNetDNS(ctx context.Context, name, typ string) ([]string, error) {
	resolver := net.DefaultResolver
	switch typ {
	case "A":
		return lookupNetAddrs(ctx, resolver, name, false)
	case "AAAA":
		return lookupNetAddrs(ctx, resolver, name, true)
	case "CNAME":
		return lookupNetCNAME(ctx, resolver, name)
	case "MX":
		return lookupNetMX(ctx, resolver, name)
	case "TXT":
		return lookupNetTXT(ctx, resolver, name)
	default:
		return lookupNetNS(ctx, resolver, name)
	}
}

func lookupNetAddrs(ctx context.Context, resolver *net.Resolver, name string, v6 bool) ([]string, error) {
	hosts, err := resolver.LookupHost(ctx, name)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		ip := net.ParseIP(host)
		if ip == nil {
			continue
		}
		if v6 {
			if ip.To4() == nil && ip.To16() != nil {
				out = append(out, ip.String())
			}
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			out = append(out, v4.String())
		}
	}
	return out, nil
}

func lookupNetCNAME(ctx context.Context, resolver *net.Resolver, name string) ([]string, error) {
	cname, err := resolver.LookupCNAME(ctx, name)
	if err != nil {
		return nil, err
	}
	if cname == "" {
		return []string{}, nil
	}
	return []string{cname}, nil
}

func lookupNetMX(ctx context.Context, resolver *net.Resolver, name string) ([]string, error) {
	rows, err := resolver.LookupMX(ctx, name)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if row == nil {
			continue
		}
		out = append(out, strconv.Itoa(int(row.Pref))+" "+row.Host)
	}
	return out, nil
}

func lookupNetTXT(ctx context.Context, resolver *net.Resolver, name string) ([]string, error) {
	rows, err := resolver.LookupTXT(ctx, name)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	return append(out, rows...), nil
}

func lookupNetNS(ctx context.Context, resolver *net.Resolver, name string) ([]string, error) {
	rows, err := resolver.LookupNS(ctx, name)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if row != nil && row.Host != "" {
			out = append(out, row.Host)
		}
	}
	return out, nil
}
