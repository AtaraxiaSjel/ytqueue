// Package config resolves runtime configuration from flags and environment
// variables, with flags taking precedence over env and env over defaults.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type Queue struct {
	ID    string
	Label string
}

type Config struct {
	Addr        string
	DBPath      string
	Queues      []Queue
	RecentLimit int
	ExtToken    string
	LogLevel    string
}

// ErrVersion signals that the caller should print the version and exit.
var ErrVersion = errors.New("version requested")

const (
	defaultAddr        = "127.0.0.1:8080"
	defaultDBPath      = "./ytqueue.db"
	defaultRecentLimit = 20
	defaultLogLevel    = "info"

	envAddr        = "YTQ_ADDR"
	envDB          = "YTQ_DB"
	envRecentLimit = "YTQ_RECENT_LIMIT"
	envLogLevel    = "YTQ_LOG_LEVEL"
	envQueues      = "YTQ_QUEUES"
	envTokenFile   = "EXT_TOKEN_FILE"
	envToken       = "EXT_TOKEN"
)

func defaultQueues() []Queue {
	return []Queue{
		{ID: "sender", Label: "Sender"},
		{ID: "viewer", Label: "Viewer"},
	}
}

type queueFlags struct {
	queues []Queue
	set    bool
}

func (q *queueFlags) String() string {
	parts := make([]string, len(q.queues))
	for i, queue := range q.queues {
		parts[i] = queue.ID + ":" + queue.Label
	}
	return strings.Join(parts, ",")
}

func (q *queueFlags) Set(value string) error {
	q.set = true
	queue, err := parseQueueSpec(value)
	if err != nil {
		return err
	}
	q.queues = append(q.queues, queue)
	return nil
}

// Load resolves configuration from args and getenv. It never accesses the
// process environment or exits directly; the caller maps errors to exit codes.
func Load(args []string, getenv func(string) string) (Config, error) {
	fs := flag.NewFlagSet("ytqueue", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		addr         = fs.String("addr", defaultAddr, "listen address")
		dbPath       = fs.String("db", defaultDBPath, "SQLite database path")
		recentLimit  = fs.String("recent-limit", strconv.Itoa(defaultRecentLimit), "recent items limit")
		logLevel     = fs.String("log-level", defaultLogLevel, "log level")
		extTokenFile = fs.String("ext-token-file", "", "file containing the extension API token")
		version      bool
		queueValues  queueFlags
	)
	fs.BoolVar(&version, "version", false, "print version and exit")
	fs.Var(&queueValues, "queue", "queue as id:label (repeatable)")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if version {
		return Config{}, ErrVersion
	}

	flagsSet := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { flagsSet[f.Name] = true })

	resolvedAddr := resolveValue(getenv, envAddr, *addr, flagsSet["addr"])
	resolvedDBPath := resolveValue(getenv, envDB, *dbPath, flagsSet["db"])

	rawLimit := resolveValue(getenv, envRecentLimit, *recentLimit, flagsSet["recent-limit"])
	limit, err := strconv.Atoi(rawLimit)
	if err != nil {
		return Config{}, fmt.Errorf("invalid recent limit %q: %w", rawLimit, err)
	}

	resolvedLogLevel := resolveValue(getenv, envLogLevel, *logLevel, flagsSet["log-level"])
	switch resolvedLogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("invalid log level %q: must be one of debug, info, warn, error", resolvedLogLevel)
	}

	queues := queueValues.queues
	if !queueValues.set {
		queues = defaultQueues()
		if raw := getenv(envQueues); raw != "" {
			queues, err = parseQueueEnv(raw)
			if err != nil {
				return Config{}, err
			}
		}
	}
	if len(queues) == 0 {
		return Config{}, errors.New("no queues configured")
	}
	if err := checkDuplicateQueues(queues); err != nil {
		return Config{}, err
	}

	tokenFile := *extTokenFile
	if tokenFile == "" {
		tokenFile = getenv(envTokenFile)
	}
	token, err := resolveToken(tokenFile, getenv(envToken))
	if err != nil {
		return Config{}, err
	}

	return Config{
		Addr:        resolvedAddr,
		DBPath:      resolvedDBPath,
		Queues:      queues,
		RecentLimit: limit,
		ExtToken:    token,
		LogLevel:    resolvedLogLevel,
	}, nil
}

func resolveValue(getenv func(string) string, envName, flagValue string, flagSet bool) string {
	if flagSet {
		return flagValue
	}
	if value := getenv(envName); value != "" {
		return value
	}
	return flagValue
}

func resolveToken(tokenFile, envTokenValue string) (string, error) {
	if tokenFile == "" {
		return strings.TrimSpace(envTokenValue), nil
	}
	data, err := os.ReadFile(tokenFile)
	if err != nil {
		return "", fmt.Errorf("read ext token file: %w", err)
	}
	token := strings.TrimSpace(string(data))
	// A token travels verbatim in a request header, so a stray second line
	// would silently corrupt authentication.
	if strings.ContainsAny(token, "\r\n") {
		return "", fmt.Errorf("ext token file %s must contain a single line", tokenFile)
	}
	return token, nil
}
