package dns

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
)

func init() {
	lookups["dns_txt_record_set_data"] = lookupTXT
	lookups["dns_cname_record_data"] = lookupCNAME
	lookups["dns_mx_record_set_data"] = lookupMX
	lookups["dns_ns_record_set_data"] = lookupNS
	lookups["dns_srv_record_set_data"] = lookupSRV
}

// TXTState records a name's TXT strings, sorted.
type TXTState struct {
	Host    string   `json:"host"`
	Records []string `json:"records"`
}

func lookupTXT(ctx context.Context, r *net.Resolver, config []byte) (any, error) {
	host, err := parseHost(config)
	if err != nil {
		return nil, err
	}
	txt, err := r.LookupTXT(ctx, host)
	if err != nil {
		return nil, err
	}
	slices.Sort(txt)
	return TXTState{Host: host, Records: txt}, nil
}

// CNAMEState records a name's canonical name (the name itself, with a
// trailing dot, when it has no CNAME).
type CNAMEState struct {
	Host  string `json:"host"`
	CNAME string `json:"cname"`
}

func lookupCNAME(ctx context.Context, r *net.Resolver, config []byte) (any, error) {
	host, err := parseHost(config)
	if err != nil {
		return nil, err
	}
	cname, err := r.LookupCNAME(ctx, host)
	if err != nil {
		return nil, err
	}
	return CNAMEState{Host: host, CNAME: cname}, nil
}

// MX is one mail exchanger.
type MX struct {
	Preference int    `json:"preference"`
	Exchange   string `json:"exchange"`
}

// MXState records a domain's mail exchangers by preference.
type MXState struct {
	Host string `json:"host"`
	MX   []MX   `json:"mx"`
}

func lookupMX(ctx context.Context, r *net.Resolver, config []byte) (any, error) {
	host, err := parseHost(config)
	if err != nil {
		return nil, err
	}
	recs, err := r.LookupMX(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]MX, len(recs))
	for i, m := range recs {
		out[i] = MX{Preference: int(m.Pref), Exchange: m.Host}
	}
	slices.SortFunc(out, func(a, b MX) int {
		return cmp.Or(cmp.Compare(a.Preference, b.Preference), cmp.Compare(a.Exchange, b.Exchange))
	})
	return MXState{Host: host, MX: out}, nil
}

// NSState records a zone's name servers, sorted.
type NSState struct {
	Host        string   `json:"host"`
	Nameservers []string `json:"nameservers"`
}

func lookupNS(ctx context.Context, r *net.Resolver, config []byte) (any, error) {
	host, err := parseHost(config)
	if err != nil {
		return nil, err
	}
	recs, err := r.LookupNS(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(recs))
	for i, ns := range recs {
		out[i] = ns.Host
	}
	slices.Sort(out)
	return NSState{Host: host, Nameservers: out}, nil
}

// SRVConfig names an SRV record set: _<service>._<proto>.<domain>.
type SRVConfig struct {
	Service string `json:"service"`
	Proto   string `json:"proto"`
	Domain  string `json:"domain"`
}

// SRV is one service location.
type SRV struct {
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	Port     int    `json:"port"`
	Target   string `json:"target"`
}

// SRVState records a service's locations by priority, then weight
// (highest first), target and port.
type SRVState struct {
	Name string `json:"name"`
	SRV  []SRV  `json:"srv"`
}

func lookupSRV(ctx context.Context, r *net.Resolver, config []byte) (any, error) {
	var c SRVConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	if c.Service == "" || c.Proto == "" || c.Domain == "" {
		return nil, fmt.Errorf("service, proto and domain are required")
	}
	name, recs, err := r.LookupSRV(ctx, c.Service, c.Proto, c.Domain)
	if err != nil {
		return nil, err
	}
	out := make([]SRV, len(recs))
	for i, s := range recs {
		out[i] = SRV{Priority: int(s.Priority), Weight: int(s.Weight), Port: int(s.Port), Target: s.Target}
	}
	// LookupSRV shuffles equal priorities by weight; sort for stable reads.
	slices.SortFunc(out, func(a, b SRV) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(b.Weight, a.Weight),
			cmp.Compare(a.Target, b.Target), cmp.Compare(a.Port, b.Port))
	})
	return SRVState{Name: name, SRV: out}, nil
}
