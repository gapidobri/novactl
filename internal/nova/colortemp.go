package nova

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"sort"
)

// ColorTempTable maps a colour temperature in kelvin to RGB brightness,
// loaded from NovaLCT's CommonData/ColorTRGBMapping.bin (an XML-serialised
// List<ColorTempRGBMapping>). NovaLCT only uses the "deg_2" entries.
type ColorTempTable map[int]RGB

type ctEntry struct {
	ColorTemp   int    `xml:"ColorTemp"`
	MapType     string `xml:"MapType"`
	RedBright   int    `xml:"RedBright"`
	GreenBright int    `xml:"GreenBright"`
	BlueBright  int    `xml:"BlueBright"`
}

func ParseColorTempTable(r io.Reader) (ColorTempTable, error) {
	var doc struct {
		Entries []ctEntry `xml:"ColorTempRGBMapping"`
	}
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("colour temperature table: %w", err)
	}
	t := ColorTempTable{}
	for _, e := range doc.Entries {
		if e.MapType != "deg_2" { // UC_MannualAdjust.LoadTheColorTempFile
			continue
		}
		if _, dup := t[e.ColorTemp]; !dup {
			t[e.ColorTemp] = RGB{byte(e.RedBright), byte(e.GreenBright), byte(e.BlueBright)}
		}
	}
	if len(t) == 0 {
		return nil, fmt.Errorf("colour temperature table: no deg_2 entries")
	}
	return t, nil
}

func LoadColorTempTable(path string) (ColorTempTable, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseColorTempTable(f)
}

// Lookup returns the RGB for kelvin. Like NovaLCT, only exact table entries
// are accepted.
func (t ColorTempTable) Lookup(kelvin int) (RGB, error) {
	if v, ok := t[kelvin]; ok {
		return v, nil
	}
	ks := t.Kelvins()
	return RGB{}, fmt.Errorf("%dK not in table (range %d-%dK, %d entries)", kelvin, ks[0], ks[len(ks)-1], len(ks))
}

// Reverse finds the colour temperature whose RGB matches v exactly, as
// NovaLCT does when it shows the current value.
func (t ColorTempTable) Reverse(v RGB) (int, bool) {
	for _, k := range t.Kelvins() {
		if t[k] == v {
			return k, true
		}
	}
	return 0, false
}

func (t ColorTempTable) Kelvins() []int {
	ks := make([]int, 0, len(t))
	for k := range t {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	return ks
}
