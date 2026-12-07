package config

import (
	"fmt"
	"regexp"
	"strings"
)

var queueIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func parseQueueSpec(s string) (Queue, error) {
	parts := strings.SplitN(s, ":", 2)
	if len(parts) != 2 {
		return Queue{}, fmt.Errorf("invalid queue %q: want id:label", s)
	}
	id, label := parts[0], parts[1]
	if !queueIDPattern.MatchString(id) {
		return Queue{}, fmt.Errorf("invalid queue id %q: must match [a-z0-9][a-z0-9_-]{0,31}", id)
	}
	if label == "" {
		return Queue{}, fmt.Errorf("invalid queue %q: label must not be empty", s)
	}
	return Queue{ID: id, Label: label}, nil
}

func parseQueueEnv(value string) ([]Queue, error) {
	specs := strings.Split(value, ",")
	queues := make([]Queue, 0, len(specs))
	for _, spec := range specs {
		queue, err := parseQueueSpec(spec)
		if err != nil {
			return nil, err
		}
		// Env values are comma-separated and single-colon, so labels containing
		// either separator are ambiguous; those must come from --queue flags.
		if strings.ContainsAny(queue.Label, ":,") {
			return nil, fmt.Errorf("invalid queue %q: env labels cannot contain ':' or ',', use --queue instead", queue.ID)
		}
		queues = append(queues, queue)
	}
	return queues, nil
}

func checkDuplicateQueues(queues []Queue) error {
	seen := make(map[string]struct{}, len(queues))
	for _, queue := range queues {
		if _, ok := seen[queue.ID]; ok {
			return fmt.Errorf("duplicate queue id %q", queue.ID)
		}
		seen[queue.ID] = struct{}{}
	}
	return nil
}
