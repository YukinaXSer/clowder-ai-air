package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func runHandoffCLI(args []string, defaultDB string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("handoff", flag.ContinueOnError)
	fs.SetOutput(out)
	apiFlag := fs.String("api", "", "Clowder API base URL")
	topicID := fs.String("topic", os.Getenv("CLOWDER_TOPIC_ID"), "Topic ID")
	fromAgent := fs.String("from", os.Getenv("CLOWDER_AGENT_ID"), "Sender agent ID")
	thenNotify := fs.String("then", "", "After parallel targets finish, notify <agentId|human>")
	title := fs.String("title", "", "Optional topic title update")
	parallel := fs.Bool("parallel", false, "Dispatch target(s) in parallel mode")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"-api": true, "--api": true,
		"-topic": true, "--topic": true,
		"-from": true, "--from": true,
		"-then": true, "--then": true,
		"-title": true, "--title": true,
	}, map[string]bool{
		"-parallel": true, "--parallel": true,
		"-h": true, "--help": true,
	})
	if err := fs.Parse(reordered); err != nil {
		return err
	}

	rest := fs.Args()
	if len(rest) < 1 {
		return fmt.Errorf("usage: clowder handoff <target[,target2]> [goal] [--then <agentId|human>] [--title <title>]")
	}

	rawTargets := strings.Split(strings.TrimSpace(rest[0]), ",")
	var targets []string
	for _, t := range rawTargets {
		if clean := strings.TrimSpace(t); clean != "" {
			targets = append(targets, clean)
		}
	}
	if len(targets) == 0 {
		return fmt.Errorf("handoff target cannot be empty")
	}

	var goal string
	if len(rest) >= 2 && rest[1] != "-" {
		goal = strings.Join(rest[1:], " ")
	} else if len(rest) == 2 && rest[1] == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		b, err := io.ReadAll(io.LimitReader(stdin, 64*1024))
		if err != nil {
			return fmt.Errorf("read goal from stdin: %w", err)
		}
		goal = string(b)
	}
	goal = strings.TrimSpace(goal)

	apiURL := resolvePeerAPIURL(*apiFlag, defaultDB)
	topic := strings.TrimSpace(*topicID)
	sender := strings.TrimSpace(*fromAgent)
	if apiURL == "" || topic == "" || sender == "" {
		return fmt.Errorf("missing CLOWDER_API_URL, CLOWDER_TOPIC_ID, or CLOWDER_AGENT_ID environment variables")
	}

	payload, err := json.Marshal(map[string]any{
		"fromAgentId": sender,
		"targets":     targets,
		"goal":        goal,
		"thenNotify":  strings.TrimSpace(*thenNotify),
		"title":       strings.TrimSpace(*title),
		"parallel":    *parallel,
	})
	if err != nil {
		return err
	}

	endpoint := apiURL + "/api/v1/topics/" + url.PathEscape(topic) + "/handoff"
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(endpoint, "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("queue handoff: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parsePeerHTTPError("handoff", resp.StatusCode, body)
	}

	var res struct {
		Action store.ActionIntent `json:"action"`
	}
	_ = json.Unmarshal(body, &res)

	labels := make([]string, 0, len(res.Action.Targets))
	for _, id := range res.Action.Targets {
		labels = append(labels, "@"+id)
	}
	if len(labels) == 0 {
		for _, id := range targets {
			labels = append(labels, "@"+id)
		}
	}
	if res.Action.Action == "parallel" {
		fmt.Fprintf(out, "已登记并行交接给 %s（本轮回复结束后自动派发）", strings.Join(labels, "、"))
	} else {
		fmt.Fprintf(out, "已登记交接给 %s（本轮回复结束后自动唤醒）", strings.Join(labels, "、"))
	}
	if res.Action.Goal != "" {
		fmt.Fprintf(out, "：%s", res.Action.Goal)
	}
	fmt.Fprintln(out)
	return nil
}
