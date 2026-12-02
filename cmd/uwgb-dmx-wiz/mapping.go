package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
)

type fixture struct {
	MAC string `json:"mac"`
	IP  string `json:"ip"`
}

type room struct {
	Name     string    `json:"name"`
	Start    int       `json:"start"`
	End      int       `json:"end"`
	Fixtures []fixture `json:"fixtures"`
	state    channelState
	desired  []byte
}

// Python's installed SQLite reader avoids adding a database runtime to the Pi.
const readAssignments = `import json,sqlite3,sys
c=sqlite3.connect("file:"+sys.argv[1]+"?mode=ro",uri=True)
bulbs={m.lower().replace(":",""):ip for m,ip in c.execute("SELECT mac,ip FROM wiz_bulb WHERE deleted=0")}
out=[]
for name,macs,start,end in c.execute("SELECT r.name,r.wiz_bulbs,a.address_start,a.address_end FROM dmx_assignments a JOIN rooms r ON a.entity_id=CAST(r.id AS TEXT) WHERE a.deleted=0 AND r.deleted=0 AND a.entity_type='room' ORDER BY a.address_start"):
 fixtures=[{"mac":m.lower().replace(":",""),"ip":bulbs.get(m.lower().replace(":",""),"")} for m in json.loads(macs)]
 out.append({"name":name,"start":start,"end":end,"fixtures":fixtures})
print(json.dumps(out))
`

func loadRooms(database string) ([]room, error) {
	b, err := exec.Command("python3", "-c", readAssignments, database).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("read assignments: %w: %s", err, b)
	}
	var rooms []room
	if err := json.Unmarshal(b, &rooms); err != nil {
		return nil, err
	}
	if len(rooms) == 0 {
		return nil, fmt.Errorf("database has no active DMX rooms")
	}
	channels := map[int]bool{}
	macs := map[string]bool{}
	for _, r := range rooms {
		if r.Start < 1 || r.End > 512 || r.End-r.Start < 4 || len(r.Fixtures) == 0 {
			return nil, fmt.Errorf("invalid assignment for %q: %d–%d", r.Name, r.Start, r.End)
		}
		for ch := r.Start; ch <= r.End; ch++ {
			if channels[ch] {
				return nil, fmt.Errorf("overlapping DMX channel %d", ch)
			}
			channels[ch] = true
		}
		for _, f := range r.Fixtures {
			if len(f.MAC) != 12 || macs[f.MAC] {
				return nil, fmt.Errorf("invalid or repeated fixture MAC %q", f.MAC)
			}
			macs[f.MAC] = true
		}
	}
	return rooms, nil
}

type channelState struct {
	previous [5]byte
	seen     bool
	rgb      bool
}

func kelvin(v byte) int {
	return int(math.Round((2700+3800*float64(v)/255)/50)) * 50
}

func (s *channelState) update(values [5]byte) ([]byte, bool) {
	if s.seen && values == s.previous {
		return nil, false
	}
	if s.seen {
		rgbChanged := values[0] != s.previous[0] || values[1] != s.previous[1] || values[2] != s.previous[2]
		cctChanged := values[4] != s.previous[4]
		if rgbChanged && !cctChanged {
			s.rgb = true
		} else if cctChanged && !rgbChanged {
			s.rgb = false
		}
	}
	s.previous, s.seen = values, true
	params := map[string]any{"state": values[3] != 0}
	if values[3] != 0 {
		params["dimming"] = max(1, int(math.Round(100*float64(values[3])/255)))
		if s.rgb {
			params["r"], params["g"], params["b"] = values[0], values[1], values[2]
			params["c"], params["w"] = 0, 0
		} else {
			params["temp"] = kelvin(values[4])
		}
	}
	b, _ := json.Marshal(map[string]any{"method": "setPilot", "params": params})
	return b, true
}
