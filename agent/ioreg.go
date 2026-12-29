package main

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// parsePlist reads an XML property list, as printed by "ioreg -a".
func parsePlist(r io.Reader) (any, error) {
	d := xml.NewDecoder(r)
	for {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local != "plist" {
			return plistValue(d, start, 0)
		}
	}
}

func plistValue(d *xml.Decoder, start xml.StartElement, depth int) (any, error) {
	if depth > 100 {
		return nil, errors.New("property list is nested too deeply")
	}
	switch start.Name.Local {
	case "dict", "array":
		dict, list, key := map[string]any{}, []any{}, ""
		for {
			token, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := token.(type) {
			case xml.EndElement:
				if start.Name.Local == "dict" {
					return dict, nil
				}
				return list, nil
			case xml.StartElement:
				if t.Name.Local == "key" {
					if err := d.DecodeElement(&key, &t); err != nil {
						return nil, err
					}
					continue
				}
				value, err := plistValue(d, t, depth+1)
				if err != nil {
					return nil, err
				}
				if start.Name.Local == "dict" {
					dict[key] = value
				} else {
					list = append(list, value)
				}
				key = ""
			}
		}
	}
	var text string
	if err := d.DecodeElement(&text, &start); err != nil {
		return nil, err
	}
	switch start.Name.Local {
	case "integer", "real":
		v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			return nil, nil
		}
		return v, nil
	case "data":
		data, _ := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), ""))
		return strings.TrimRight(string(data), "\x00"), nil
	case "true", "false":
		return start.Name.Local == "true", nil
	}
	return text, nil
}

// parseAccelerators reads "ioreg -a -r -d 1 -c IOAccelerator". names has the
// product names of Intel Macs' GPUs by PCI device ID.
func parseAccelerators(r io.Reader, names map[string]string) ([]GPU, error) {
	root, err := parsePlist(r)
	if errors.Is(err, io.EOF) {
		return nil, nil // ioreg prints nothing when there is no match
	}
	if err != nil {
		return nil, err
	}
	list, _ := root.([]any)
	count := map[string]int{}
	var gpus []GPU
	for _, item := range list {
		props, ok := item.(map[string]any)
		if !ok {
			continue
		}
		stats, ok := props["PerformanceStatistics"].(map[string]any)
		if !ok {
			continue
		}
		class, _ := props["IOClass"].(string)
		if class == "" {
			class = "gpu"
		}
		count[class]++
		g := GPU{ID: fmt.Sprintf("%s-%d", class, count[class])}
		for _, key := range []string{"Device Utilization %", "GPU Activity(%)"} {
			if v, ok := stats[key].(float64); ok {
				g.Usage = percent(v)
				break
			}
		}
		g.Name, _ = props["model"].(string)
		if g.Name == "" {
			match := fmt.Sprint(props["IOPCIPrimaryMatch"], " ", props["IOPCIMatch"])
			g.Name = matchPCIName(match, names)
		}
		if g.Name == "" {
			g.Name = class
		}
		gpus = append(gpus, g)
	}
	return gpus, nil
}

// matchPCIName finds a name for a driver's list of "0x<device><vendor>" IDs.
func matchPCIName(match string, names map[string]string) string {
	for _, field := range strings.Fields(strings.ToLower(match)) {
		id, _, _ := strings.Cut(strings.TrimPrefix(field, "0x"), "&")
		if len(id) == 8 && names[id[:4]] != "" {
			return names[id[:4]]
		}
	}
	return ""
}

// parseDisplays reads "system_profiler SPDisplaysDataType -json".
func parseDisplays(data []byte) map[string]string {
	var report struct {
		Displays []map[string]any `json:"SPDisplaysDataType"`
	}
	names := map[string]string{}
	if json.Unmarshal(data, &report) != nil {
		return names
	}
	for _, d := range report.Displays {
		id, _ := d["spdisplays_device-id"].(string)
		name, _ := d["sppci_model"].(string)
		if id = strings.TrimPrefix(strings.ToLower(id), "0x"); id != "" && name != "" {
			names[id] = name
		}
	}
	return names
}
