package oracle

import (
	"strings"

	"github.com/gijzelaerr/s7-go/server"
)

func serverInputs(cpuText, clockText, areas string) (byte, server.Clock, []*server.Area, bool) {
	cpu, ok := nat(cpuText)
	if !ok {
		return 0, server.Clock{}, nil, false
	}
	f, ok := nats(strings.Split(clockText, "."))
	if !ok || len(f) != 8 {
		return 0, server.Clock{}, nil, false
	}
	now := server.Clock{Year: f[0], Month: f[1], Day: f[2], Hour: f[3], Minute: f[4], Second: f[5], Millisecond: f[6], Weekday: f[7]}
	var mem []*server.Area
	if areas != "-" {
		for _, text := range strings.Split(areas, ",") {
			p := strings.Split(text, ".")
			if len(p) != 4 {
				return 0, server.Clock{}, nil, false
			}
			code, ok1 := nat(p[0])
			index, ok2 := nat(p[1])
			data, ok3 := unhex(p[3])
			if !ok1 || !ok2 || !ok3 {
				return 0, server.Clock{}, nil, false
			}
			mem = append(mem, &server.Area{Code: byte(code), Index: index, Data: data, ReadOnly: p[2] == "1"})
		}
	}
	return byte(cpu), now, mem, true
}

func showAreas(mem []*server.Area) string {
	if len(mem) == 0 {
		return "-"
	}
	parts := make([]string, len(mem))
	for i, a := range mem {
		ro := "0"
		if a.ReadOnly {
			ro = "1"
		}
		parts[i] = itoa(int(a.Code)) + "." + itoa(a.Index) + "." + ro + "." + dashHex(a.Data)
	}
	return strings.Join(parts, ",")
}

func init() {
	register("serverjob", func(a []string) string {
		if len(a) != 4 {
			return reject
		}
		cpu, now, mem, ok := serverInputs(a[0], a[1], a[2])
		if !ok {
			return reject
		}
		var pdus [][]byte
		for _, h := range strings.Split(a[3], ",") {
			d, ok := unhex(h)
			if !ok {
				return reject
			}
			pdus = append(pdus, d)
		}
		sent, cpu := server.Serve(now, cpu, mem, pdus)
		texts := make([]string, len(sent))
		for i, frames := range sent {
			if len(frames) == 0 {
				texts[i] = "-"
				continue
			}
			fs := make([]string, len(frames))
			for j, f := range frames {
				fs[j] = dashHex(f)
			}
			texts[i] = strings.Join(fs, "+")
		}
		return accept(strings.Join(texts, ";"), itoa(int(cpu)), showAreas(mem))
	})
	register("serversession", func(a []string) string {
		if len(a) != 4 {
			return reject
		}
		cpu, now, mem, ok := serverInputs(a[0], a[1], a[2])
		stream, ok2 := unhex(a[3])
		if !ok || !ok2 {
			return reject
		}
		out, cpu := server.Session(now, cpu, mem, stream)
		return accept(dashHex(out), itoa(int(cpu)), showAreas(mem))
	})
}
