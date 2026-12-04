package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

func dockerClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", "/var/run/docker.sock")
			},
		},
	}
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <container-id> <uid>\n", os.Args[0])
		os.Exit(1)
	}
	cid := os.Args[1]
	uid := os.Args[2]

	hc := dockerClient()

	// 1. Create TTY exec as numeric UID (intentionally NOT in /etc/passwd)
	createReq := map[string]any{
		"AttachStdin":  true,
		"AttachStdout": true,
		"AttachStderr": true,
		"Tty":          true,
		"User":         uid,
		"WorkingDir":   "/srv/sites/site1/public",
		"Env": []string{
			"HOME=/srv/sites/site1/tmp",
			"TERM=xterm-256color",
			`PS1=woodev@site1:\w$ `,
		},
		"Cmd": []string{"/bin/bash", "--norc", "--noprofile", "-i"},
	}
	bodyBytes, _ := json.Marshal(createReq)
	resp, err := hc.Post("http://docker/containers/"+cid+"/exec", "application/json", bytes.NewReader(bodyBytes))
	if err != nil {
		panic(err)
	}
	var createRes struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&createRes); err != nil {
		panic(err)
	}
	resp.Body.Close()
	if createRes.ID == "" {
		panic("empty exec ID")
	}
	fmt.Printf("[T1] Created exec ID=%s with User=%s (not in /etc/passwd)\n", createRes.ID[:12], uid)

	// 2. Attach TTY by hijacking /exec/{id}/start over unix socket
	conn, err := net.Dial("unix", "/var/run/docker.sock")
	if err != nil {
		panic(err)
	}
	startBody := `{"Detach":false,"Tty":true}`
	rawReq := fmt.Sprintf(
		"POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: %d\r\n\r\n%s",
		createRes.ID, len(startBody), startBody,
	)
	if _, err := conn.Write([]byte(rawReq)); err != nil {
		panic(err)
	}

	br := bufio.NewReader(conn)
	httpResp, err := http.ReadResponse(br, nil)
	if err != nil {
		panic(err)
	}
	if httpResp.StatusCode != http.StatusSwitchingProtocols {
		panic(fmt.Sprintf("expected 101, got %d", httpResp.StatusCode))
	}
	fmt.Println("[T2] Hijacked TTY stream (HTTP 101 Switching Protocols)")

	outCh := make(chan string, 256)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := br.Read(buf)
			if n > 0 {
				outCh <- string(buf[:n])
			}
			if err != nil {
				close(outCh)
				return
			}
		}
	}()

	readUntil := func(substr string, timeout time.Duration) string {
		var sb strings.Builder
		deadline := time.After(timeout)
		for {
			select {
			case chunk, ok := <-outCh:
				if !ok {
					return sb.String()
				}
				sb.WriteString(chunk)
				if strings.Contains(sb.String(), substr) {
					return sb.String()
				}
			case <-deadline:
				return sb.String()
			}
		}
	}

	// Wait for initial custom prompt (no "I have no name!")
	initOut := readUntil("woodev@site1:", 5*time.Second)
	fmt.Printf("[T3] Prompt check (no 'I have no name!'): hasPrompt=%v hasNoName=%v\n",
		strings.Contains(initOut, "woodev@site1:/srv/sites/site1/public$"),
		strings.Contains(initOut, "I have no name!"))

	// 3. Test resize via /exec/{id}/resize?h=40&w=120
	resizeReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://docker/exec/%s/resize?h=40&w=120", createRes.ID), nil)
	rResp, err := hc.Do(resizeReq)
	if err != nil {
		panic(err)
	}
	io.Copy(io.Discard, rResp.Body)
	rResp.Body.Close()

	_, _ = conn.Write([]byte("id && stty size && echo __RESIZE_\"DONE\"__\n"))
	resizeOut := readUntil("__RESIZE_DONE__", 5*time.Second)
	fmt.Printf("[T4] UID & TTY resize check:\n%s\n", strings.TrimSpace(resizeOut))

	// 4. Test Ctrl-C (\x03) interrupting sleep 30
	_, _ = conn.Write([]byte("sleep 30\n"))
	time.Sleep(400 * time.Millisecond)
	tCtrl := time.Now()
	_, _ = conn.Write([]byte("\x03"))
	time.Sleep(200 * time.Millisecond)
	_, _ = conn.Write([]byte("echo __CTRLC_\"OK\"__\n"))
	ctrlOut := readUntil("__CTRLC_OK__", 5*time.Second)
	fmt.Printf("[T5] Ctrl-C interrupted sleep 30 in %s: ok=%v\n", time.Since(tCtrl).Round(time.Millisecond), strings.Contains(ctrlOut, "__CTRLC_OK__"))

	// 5. Interactive `wp plugin list` as site UID (no --allow-root needed!)
	_, _ = conn.Write([]byte("wp plugin list && echo __WP_\"DONE\"__\n"))
	wpOut := readUntil("__WP_DONE__", 15*time.Second)
	fmt.Printf("[T6] Interactive `wp plugin list` under UID %s:\n%s\n", uid, strings.TrimSpace(wpOut))

	// 6. Simulate browser tab close: send Ctrl-C, pause, Ctrl-D (\x04) + exit, close TCP conn
	_, _ = conn.Write([]byte("\x03"))
	time.Sleep(150 * time.Millisecond)
	_, _ = conn.Write([]byte("exit\n"))
	time.Sleep(300 * time.Millisecond)
	_ = conn.Close()

	// Inspect exec status via Engine API to confirm Running == false
	time.Sleep(500 * time.Millisecond)
	iResp, err := hc.Get("http://docker/exec/" + createRes.ID + "/json")
	if err != nil {
		panic(err)
	}
	var execState struct {
		Running  bool `json:"Running"`
		ExitCode int  `json:"ExitCode"`
		Pid      int  `json:"Pid"`
	}
	_ = json.NewDecoder(iResp.Body).Decode(&execState)
	iResp.Body.Close()
	fmt.Printf("[T7] Exec cleanup after tab close: Running=%v ExitCode=%d\n", execState.Running, execState.ExitCode)
	if execState.Running {
		os.Exit(1)
	}
}
