package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

var version = "development"

type bulbNetwork struct {
	conn  *net.UDPConn
	mu    sync.Mutex
	known map[string]bool
	ips   map[string]discoveredAddress
}

type discoveredAddress struct {
	ip       net.IP
	verified time.Time
}

func (n *bulbNetwork) learn(mac string, ip net.IP, now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for oldMAC, old := range n.ips {
		if oldMAC != mac && old.ip.Equal(ip) {
			delete(n.ips, oldMAC)
		}
	}
	if n.known[mac] {
		if old, ok := n.ips[mac]; !ok || !old.ip.Equal(ip) {
			log.Printf("discovered fixture=%s ip=%s", mac, ip)
		}
		n.ips[mac] = discoveredAddress{ip: ip, verified: now}
	}
}

func (n *bulbNetwork) address(mac string, now time.Time) net.IP {
	n.mu.Lock()
	defer n.mu.Unlock()
	address, ok := n.ips[mac]
	if !ok || now.Sub(address.verified) >= time.Minute {
		delete(n.ips, mac)
		return nil
	}
	return address.ip
}

func newNetwork(rooms []room) (*bulbNetwork, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return nil, err
	}
	n := &bulbNetwork{conn: conn, known: map[string]bool{}, ips: map[string]discoveredAddress{}}
	for _, r := range rooms {
		for _, f := range r.Fixtures {
			n.known[f.MAC] = true
		}
	}
	go func() {
		buf := make([]byte, 8192)
		for {
			count, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			var reply struct {
				Method string `json:"method"`
				Result struct {
					MAC string `json:"mac"`
				} `json:"result"`
			}
			if json.Unmarshal(buf[:count], &reply) == nil && reply.Method == "getSystemConfig" && reply.Result.MAC != "" {
				n.learn(reply.Result.MAC, addr.IP, time.Now())
			}
		}
	}()
	return n, nil
}

func (n *bulbNetwork) discover(rooms []room, broadcast string) {
	request := []byte(`{"method":"getSystemConfig","params":{}}`)
	n.conn.WriteToUDP(request, &net.UDPAddr{IP: net.ParseIP(broadcast), Port: 38899})
	for _, r := range rooms {
		for _, f := range r.Fixtures {
			found := n.address(f.MAC, time.Now()) != nil
			if ip := net.ParseIP(f.IP); !found && ip != nil {
				n.conn.WriteToUDP(request, &net.UDPAddr{IP: ip, Port: 38899})
			}
		}
	}
}

func (r *room) logState() {
	mode := "CCT"
	if r.state.rgb {
		mode = "RGB"
	}
	log.Printf("room=%q channels=%d-%d raw=%v mode=%s command=%s", r.Name, r.Start, r.Start+4, r.state.previous, mode, r.desired)
}

func run() error {
	serialPath := flag.String("serial", "/dev/ttyUSB0", "DMX serial adapter")
	database := flag.String("database", "/home/pi/atxled/user-data/zpds.db", "read-only ATX assignment database")
	broadcast := flag.String("broadcast", "10.100.79.255", "fixture LAN broadcast address")
	dryRun := flag.Bool("dry-run", false, "read and log DMX without sending lighting commands")
	showVersion := flag.Bool("version", false, "print build revision")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if net.ParseIP(*broadcast).To4() == nil {
		return fmt.Errorf("invalid IPv4 broadcast address %q", *broadcast)
	}
	rooms, err := loadRooms(*database)
	if err != nil {
		return err
	}
	port, closePort, err := openSerial(*serialPath)
	if err != nil {
		return err
	}
	defer closePort()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var network *bulbNetwork
	if !*dryRun {
		network, err = newNetwork(rooms)
		if err != nil {
			return err
		}
		defer network.conn.Close()
		network.discover(rooms, *broadcast)
	}
	frames := make(chan []byte, 32)
	readErrors := make(chan error, 1)
	go func() {
		var parser frameParser
		buf := make([]byte, 4096)
		for {
			n, err := port.Read(buf)
			if err != nil {
				readErrors <- err
				return
			}
			parser.feed(buf[:n], func(frame []byte) {
				select {
				case frames <- frame:
				case <-ctx.Done():
				}
			})
		}
	}()
	sendTick := time.NewTicker(10 * time.Millisecond)
	defer sendTick.Stop()
	discoveryTick := time.NewTicker(30 * time.Second)
	defer discoveryTick.Stop()
	statusTick := time.NewTicker(30 * time.Second)
	defer statusTick.Stop()
	lastSent := map[string][]byte{}
	lastTime := map[string]time.Time{}
	var frameCount uint64
	var targets []struct{ room, fixture int }
	for i := range rooms {
		for j := range rooms[i].Fixtures {
			targets = append(targets, struct{ room, fixture int }{i, j})
		}
	}
	nextTarget := 0
	var lastAttempt time.Time
	log.Printf("started revision=%s rooms=%d dry_run=%t mapping=RGB,intensity,CCT startup=CCT tie=keep-current", version, len(rooms), *dryRun)
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-readErrors:
			return fmt.Errorf("read DMX: %w", err)
		case frame := <-frames:
			frameCount++
			for i := range rooms {
				r := &rooms[i]
				values := [5]byte(frame[r.Start-1 : r.Start+4])
				if command, changed := r.state.update(values); changed {
					r.desired = command
					if *dryRun || frameCount == 1 {
						r.logState()
					}
				}
			}
		case <-sendTick.C:
			if network == nil || time.Since(lastAttempt) < 10*time.Millisecond {
				continue
			}
			now := time.Now()
			for checked := 0; checked < len(targets); checked++ {
				target := targets[nextTarget]
				nextTarget = (nextTarget + 1) % len(targets)
				r := rooms[target.room]
				if len(r.desired) == 0 {
					continue
				}
				f := r.Fixtures[target.fixture]
				if bytes.Equal(lastSent[f.MAC], r.desired) && now.Sub(lastTime[f.MAC]) < 5*time.Second {
					continue
				}
				ip := network.address(f.MAC, now)
				if ip == nil {
					continue
				}
				lastAttempt = time.Now()
				if _, err := network.conn.WriteToUDP(r.desired, &net.UDPAddr{IP: ip, Port: 38899}); err != nil {
					log.Printf("send fixture=%s: %v", f.MAC, err)
				} else {
					lastSent[f.MAC], lastTime[f.MAC] = r.desired, now
				}
				break
			}
		case <-discoveryTick.C:
			if network != nil {
				network.discover(rooms, *broadcast)
			}
		case <-statusTick.C:
			count := 0
			if network != nil {
				network.mu.Lock()
				count = len(network.ips)
				network.mu.Unlock()
			}
			log.Printf("status frames=%d discovered=%d rooms=%d", frameCount, count, len(rooms))
			for i := range rooms {
				if rooms[i].state.seen {
					rooms[i].logState()
				}
			}
		}
	}
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
