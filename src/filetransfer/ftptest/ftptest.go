package ftptest

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type Server struct {
	t      testing.TB
	ln     net.Listener
	mu     sync.Mutex
	files  map[string][]byte
	dirs   map[string]bool
	NoMLSD bool
	// HideDotfiles hides names starting with a dot from MLSD and a plain LIST, like many receivers do.
	// "LIST -a" still shows them. RMD refuses a folder that still has items inside.
	HideDotfiles bool
	NoEPSV       bool
	Password     string
	conns        []net.Conn

	// Features, when set, is answered to FEAT. Without it FEAT is "unknown", like a very old server.
	Features []string
	// DataDelay sleeps after every 16 KB moved over a data connection, to make transfers last.
	DataDelay time.Duration
	// DeleteDelay sleeps before every DELE and RMD, to make a big delete last.
	DeleteDelay time.Duration
	maxConns    int
	// DropSTORAfter makes the next STOR keep only this many bytes and then abort with 426.
	DropSTORAfter int

	active  int
	utf8On  bool
	logins  int
	maxSeen int
}

// SetMaxConns refuses control connections beyond n with "421" (0 means no limit).
func (s *Server) SetMaxConns(n int) {
	s.mu.Lock()
	s.maxConns = n
	s.mu.Unlock()
}

func Start(t testing.TB) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{t: t, ln: ln, files: map[string][]byte{}, dirs: map[string]bool{"/": true}, Password: "secret"}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			if s.maxConns > 0 && s.active >= s.maxConns {
				s.mu.Unlock()
				fmt.Fprint(c, "421 too many connections\r\n")
				c.Close()
				continue
			}
			s.active++
			if s.active > s.maxSeen {
				s.maxSeen = s.active
			}
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go func() {
				s.serve(c)
				s.mu.Lock()
				s.active--
				s.mu.Unlock()
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		s.DropAll()
	})
	return s
}

// UTF8On reports whether a client switched the server to UTF-8 with OPTS.
func (s *Server) UTF8On() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.utf8On
}

// MaxConnections is the most control connections that were open at the same time.
func (s *Server) MaxConnections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxSeen
}

// Port is the TCP port the server listens on.
func (s *Server) Port() int { return s.ln.Addr().(*net.TCPAddr).Port }

// DropAll closes every open control connection.
func (s *Server) DropAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

// Put stores a file (absolute path) on the server.
func (s *Server) Put(name string, data []byte) {
	s.mu.Lock()
	s.files[name] = append([]byte(nil), data...)
	s.mu.Unlock()
}

// Get returns a stored file.
func (s *Server) Get(name string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.files[name]
	return append([]byte(nil), d...), ok
}

func (s *Server) listing(dir string, mlsd bool) string {
	showHidden := false
	if rest, ok := strings.CutPrefix(dir, "-a"); ok {
		dir, showHidden = strings.TrimSpace(rest), true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	hidden := func(name string) bool {
		return s.HideDotfiles && !showHidden && strings.HasPrefix(path.Base(name), ".")
	}
	dir = path.Clean("/" + dir)
	var lines []string
	for name, data := range s.files {
		if path.Dir(name) == dir && !hidden(name) {
			if mlsd {
				lines = append(lines, fmt.Sprintf("type=file;size=%d;modify=20240102030405;unix.mode=0644; %s", len(data), path.Base(name)))
			} else {
				lines = append(lines, fmt.Sprintf("-rw-r--r-- 1 root root %d Jan  2 2024 %s", len(data), path.Base(name)))
			}
		}
	}
	for d := range s.dirs {
		if d != "/" && path.Dir(d) == dir && !hidden(d) {
			if mlsd {
				lines = append(lines, "type=dir;modify=20240102030405; "+path.Base(d))
			} else {
				lines = append(lines, "drwxr-xr-x 2 root root 4096 Jan  2 2024 "+path.Base(d))
			}
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\r\n") + "\r\n"
}

func (s *Server) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	reply := func(format string, args ...any) { fmt.Fprintf(c, format+"\r\n", args...) }
	reply("220 mini")
	var data net.Listener
	var rest int64
	user := ""
	defer func() {
		if data != nil {
			data.Close()
		}
	}()
	openData := func(code int, text string) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			reply("425 no data")
			return
		}
		if data != nil {
			data.Close()
		}
		data = l
		p := l.Addr().(*net.TCPAddr).Port
		if code == 229 {
			reply("229 Entering Extended Passive Mode (|||%d|)", p)
		} else {
			reply("227 Entering Passive Mode (127,0,0,1,%d,%d)", p/256, p%256)
		}
	}
	accept := func() net.Conn {
		if data == nil {
			return nil
		}
		defer func() { data.Close(); data = nil }()
		if tl, ok := data.(*net.TCPListener); ok {
			tl.SetDeadline(time.Now().Add(5 * time.Second))
		}
		dc, err := data.Accept()
		if err != nil {
			return nil
		}
		return dc
	}
	abs := func(p string) string { return path.Clean("/" + p) }
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd, arg, _ := strings.Cut(line, " ")
		cmd = strings.ToUpper(cmd)
		switch cmd {
		case "USER":
			user = arg
			reply("331 password please")
		case "PASS":
			if user != "" && arg == s.Password {
				reply("230 ok")
			} else {
				reply("530 login incorrect")
			}
		case "TYPE":
			reply("200 binary")
		case "NOOP":
			reply("200 ok")
		case "QUIT":
			reply("221 bye")
			return
		case "PWD":
			reply(`257 "/"`)
		case "CWD":
			s.mu.Lock()
			ok := s.dirs[abs(arg)]
			s.mu.Unlock()
			if ok {
				reply("250 ok")
			} else {
				reply("550 no such directory")
			}
		case "EPSV":
			if s.NoEPSV {
				reply("502 not implemented")
			} else {
				openData(229, "")
			}
		case "PASV":
			openData(227, "")
		case "REST":
			rest, _ = strconv.ParseInt(arg, 10, 64)
			reply("350 restarting at %d", rest)
		case "SIZE":
			if d, ok := s.Get(abs(arg)); ok {
				reply("213 %d", len(d))
			} else {
				reply("550 file not found")
			}
		case "MLSD", "LIST":
			if cmd == "MLSD" && s.NoMLSD {
				reply("500 unknown command")
				continue
			}
			listArg := arg
			if rest, found := strings.CutPrefix(arg, "-a"); found {
				listArg = strings.TrimSpace(rest)
			}
			s.mu.Lock()
			ok := s.dirs[abs(listArg)]
			s.mu.Unlock()
			if !ok {
				if data != nil {
					data.Close()
					data = nil
				}
				reply("550 no such directory")
				continue
			}
			reply("150 here it comes")
			if dc := accept(); dc != nil {
				io.WriteString(dc, s.listing(arg, cmd == "MLSD"))
				dc.Close()
			}
			reply("226 done")
		case "RETR":
			d, ok := s.Get(abs(arg))
			if !ok {
				if data != nil {
					data.Close()
					data = nil
				}
				reply("550 file not found")
				continue
			}
			reply("150 sending")
			if dc := accept(); dc != nil {
				if rest > int64(len(d)) {
					rest = int64(len(d))
				}
				body := d[rest:]
				for len(body) > 0 {
					n := min(16<<10, len(body))
					if _, err := dc.Write(body[:n]); err != nil {
						break
					}
					body = body[n:]
					if s.DataDelay > 0 {
						time.Sleep(s.DataDelay)
					}
				}
				dc.Close()
			}
			rest = 0
			reply("226 done")
		case "STOR":
			reply("150 receiving")
			if dc := accept(); dc != nil {
				s.mu.Lock()
				drop := s.DropSTORAfter
				s.DropSTORAfter = 0
				s.mu.Unlock()
				var body []byte
				buf := make([]byte, 16<<10)
				dropped := false
				for {
					n, err := dc.Read(buf)
					body = append(body, buf[:n]...)
					if drop > 0 && len(body) >= drop {
						body = body[:drop]
						dropped = true
						break
					}
					if err != nil {
						break
					}
					if s.DataDelay > 0 {
						time.Sleep(s.DataDelay)
					}
				}
				dc.Close()
				s.mu.Lock()
				old := s.files[abs(arg)]
				if rest > 0 && int(rest) <= len(old) {
					body = append(append([]byte(nil), old[:rest]...), body...)
				}
				s.files[abs(arg)] = body
				s.mu.Unlock()
				rest = 0
				if dropped {
					reply("426 connection closed; transfer aborted")
					continue
				}
			}
			rest = 0
			reply("226 done")
		case "DELE":
			if s.DeleteDelay > 0 {
				time.Sleep(s.DeleteDelay)
			}
			s.mu.Lock()
			_, ok := s.files[abs(arg)]
			delete(s.files, abs(arg))
			s.mu.Unlock()
			if ok {
				reply("250 deleted")
			} else {
				reply("550 file not found")
			}
		case "MKD":
			s.mu.Lock()
			s.dirs[abs(arg)] = true
			s.mu.Unlock()
			reply(`257 "%s" created`, abs(arg))
		case "RMD":
			if s.DeleteDelay > 0 {
				time.Sleep(s.DeleteDelay)
			}
			s.mu.Lock()
			target := abs(arg)
			busy := false
			for name := range s.files {
				if path.Dir(name) == target {
					busy = true
				}
			}
			for d := range s.dirs {
				if d != target && path.Dir(d) == target {
					busy = true
				}
			}
			if !busy {
				delete(s.dirs, target)
			}
			s.mu.Unlock()
			if busy {
				reply("550 Directory not empty")
			} else {
				reply("250 removed")
			}
		case "RNFR":
			rest = 0
			reply("350 ready")
			line, _ = r.ReadString('\n')
			_, to, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
			s.mu.Lock()
			if d, ok := s.files[abs(arg)]; ok {
				s.files[abs(to)] = d
				delete(s.files, abs(arg))
				reply("250 renamed")
			} else {
				reply("550 file not found")
			}
			s.mu.Unlock()
		case "SITE":
			reply("200 ok")
		case "MFMT":
			reply("500 not supported")
		case "FEAT":
			if len(s.Features) == 0 {
				reply("500 unknown command")
				continue
			}
			fmt.Fprint(c, "211-Features:\r\n")
			for _, f := range s.Features {
				fmt.Fprintf(c, " %s\r\n", f)
			}
			reply("211 End")
		case "OPTS":
			if strings.EqualFold(arg, "UTF8 ON") {
				s.mu.Lock()
				s.utf8On = true
				s.mu.Unlock()
				reply("200 UTF8 set to on")
			} else {
				reply("501 option not understood")
			}
		default:
			reply("500 unknown command")
		}
	}
}

// MkDir creates a directory (absolute path).
func (s *Server) MkDir(p string) {
	s.mu.Lock()
	s.dirs[path.Clean("/"+p)] = true
	s.mu.Unlock()
}

// Files lists the stored file paths.
func (s *Server) Files() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.files))
	for n := range s.files {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
