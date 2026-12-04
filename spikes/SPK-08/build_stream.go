package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"
)

type buildEvent struct {
	Stream      string `json:"stream"`
	Status      string `json:"status"`
	Error       string `json:"error"`
	ErrorDetail *struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <dockerfile> <tag>\n", os.Args[0])
		os.Exit(1)
	}
	dfPath := os.Args[1]
	tag := os.Args[2]

	dfBytes, err := os.ReadFile(dfPath)
	if err != nil {
		panic(err)
	}

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	hdr := &tar.Header{
		Name: "Dockerfile",
		Mode: 0o644,
		Size: int64(len(dfBytes)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		panic(err)
	}
	if _, err := tw.Write(dfBytes); err != nil {
		panic(err)
	}
	if err := tw.Close(); err != nil {
		panic(err)
	}

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", "/var/run/docker.sock")
			},
		},
	}

	q := url.Values{}
	q.Set("t", tag)
	q.Set("rm", "true")
	q.Set("labels", `{"dev.woodev.managed":"true","dev.woodev.spike":"SPK-08"}`)

	req, err := http.NewRequest(http.MethodPost, "http://docker/build?"+q.Encode(), bytes.NewReader(tarBuf.Bytes()))
	if err != nil {
		panic(err)
	}
	req.Header.Set("Content-Type", "application/x-tar")

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(os.Stderr, "docker /build HTTP %d: %s\n", resp.StatusCode, string(body))
		os.Exit(1)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	events := 0
	for scanner.Scan() {
		line := scanner.Bytes()
		var ev buildEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		events++
		if ev.Error != "" {
			fmt.Fprintf(os.Stderr, "[BUILD ERROR] %s\n", ev.Error)
			os.Exit(1)
		}
		if ev.Stream != "" {
			if bytes.HasPrefix([]byte(ev.Stream), []byte("Step ")) || bytes.HasPrefix([]byte(ev.Stream), []byte(" ---> Using cache")) || bytes.HasPrefix([]byte(ev.Stream), []byte("Successfully ")) {
				fmt.Print("  " + ev.Stream)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		panic(err)
	}
	fmt.Printf("[OK] Engine API /build finished tag=%s events=%d duration=%s\n", tag, events, time.Since(start).Round(time.Millisecond))
}
