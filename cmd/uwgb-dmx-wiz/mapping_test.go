package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLastChangePriority(t *testing.T) {
	var state channelState
	steps := []struct {
		name   string
		values [5]byte
		params string
	}{
		{"startup CCT despite red", [5]byte{255, 0, 0, 255, 121}, `{"state":true,"dimming":100,"temp":4500}`},
		{"brightness retains CCT", [5]byte{255, 0, 0, 128, 121}, `{"state":true,"dimming":50,"temp":4500}`},
		{"RGB change selects RGB", [5]byte{0, 255, 0, 128, 121}, `{"state":true,"dimming":50,"r":0,"g":255,"b":0,"c":0,"w":0}`},
		{"simultaneous changes keep RGB", [5]byte{0, 0, 255, 128, 154}, `{"state":true,"dimming":50,"r":0,"g":0,"b":255,"c":0,"w":0}`},
		{"CCT change selects CCT", [5]byte{0, 0, 255, 128, 20}, `{"state":true,"dimming":50,"temp":3000}`},
		{"simultaneous changes keep CCT", [5]byte{255, 0, 0, 128, 121}, `{"state":true,"dimming":50,"temp":4500}`},
		{"zero intensity is off", [5]byte{255, 0, 0, 0, 121}, `{"state":false}`},
		{"RGB change while off remembered", [5]byte{0, 255, 0, 0, 121}, `{"state":false}`},
		{"brightness restores chosen RGB", [5]byte{0, 255, 0, 255, 121}, `{"state":true,"dimming":100,"r":0,"g":255,"b":0,"c":0,"w":0}`},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			b, changed := state.update(step.values)
			if !changed {
				t.Fatal("input change produced no command")
			}
			var got struct {
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			json.Unmarshal([]byte(step.params), &want)
			if got.Method != "setPilot" || !reflect.DeepEqual(got.Params, want) {
				t.Fatalf("got %s, want params %s", b, step.params)
			}
			if _, changed := state.update(step.values); changed {
				t.Fatal("unchanged frame generated another command")
			}
		})
	}
}

func TestCCTReferenceValues(t *testing.T) {
	for _, pair := range [][2]int{{0, 2700}, {20, 3000}, {121, 4500}, {154, 5000}, {255, 6500}} {
		if got := kelvin(byte(pair[0])); got != pair[1] {
			t.Errorf("DMX %d gave %d K, want %d K", pair[0], got, pair[1])
		}
	}
}

func TestDatabaseControlsAssignedFixturesOnly(t *testing.T) {
	db := filepath.Join(t.TempDir(), "zpds.db")
	source := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
c.executescript('''
CREATE TABLE rooms(id INTEGER,name TEXT,wiz_bulbs TEXT,deleted INTEGER);
CREATE TABLE dmx_assignments(entity_id TEXT,entity_type TEXT,address_start INTEGER,address_end INTEGER,deleted INTEGER);
CREATE TABLE wiz_bulb(mac TEXT,ip TEXT,deleted INTEGER);
INSERT INTO rooms VALUES(1,'426 Entrance 1','["9877d506d8e8"]',0),(2,'deleted room','["9877d506d58e"]',1),(3,'unassigned discovery','["9877d506d58e"]',0);
INSERT INTO dmx_assignments VALUES('1','room',1,8,0),('2','room',9,16,0),('3','room',17,24,1);
INSERT INTO wiz_bulb VALUES('9877d506d8e8','10.100.64.53',0),('9877d506d58e','10.100.72.82',0);
''')
c.commit()
`
	if out, err := exec.Command("python3", "-c", source, db).CombinedOutput(); err != nil {
		t.Fatalf("create database: %v: %s", err, out)
	}
	rooms, err := loadRooms(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(rooms) != 1 || rooms[0].Name != "426 Entrance 1" || rooms[0].Start != 1 || rooms[0].End != 8 || !reflect.DeepEqual(rooms[0].Fixtures, []fixture{{MAC: "9877d506d8e8", IP: "10.100.64.53"}}) {
		t.Fatalf("incorrect fixture assignment: %+v", rooms)
	}
}
