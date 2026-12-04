package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestBuildKeyValues(t *testing.T) {
	large := strings.Repeat("x", maxValueBytes+50)

	// MGET returns nil for both missing and non-string keys; `types` (populated by
	// the handler only for nil entries) disambiguates them.
	keys := []string{"missing", "small", "large", "nonstring", "binary"}
	vals := []interface{}{nil, "hello", large, nil, "\xff\xfe\x01data"}
	types := []string{"none", "", "", "list", ""}

	out := buildKeyValues(keys, vals, types)

	if len(out) != len(keys) {
		t.Fatalf("expected %d entries, got %d", len(keys), len(out))
	}

	// missing key -> status MISSING, nil value
	if out[0].Status != KeyValueStatusMissing || out[0].Value != nil {
		t.Errorf("missing key: expected status=MISSING value=nil, got %+v", out[0])
	}

	// small string -> status OK, untruncated, size == byte length
	if out[1].Status != KeyValueStatusOK || out[1].Truncated || out[1].Size != len("hello") || out[1].Value == nil || *out[1].Value != "hello" {
		t.Errorf("small key: unexpected result %+v", out[1])
	}

	// large string -> status OK, truncated to maxValueBytes, size == original length
	if out[2].Status != KeyValueStatusOK || !out[2].Truncated || out[2].Value == nil {
		t.Errorf("large key: expected status=OK truncated=true with value, got %+v", out[2])
	}
	if out[2].Size != len(large) {
		t.Errorf("large key: expected size=%d (original), got %d", len(large), out[2].Size)
	}
	if len(*out[2].Value) > maxValueBytes {
		t.Errorf("large key: expected value truncated to at most %d bytes, got %d", maxValueBytes, len(*out[2].Value))
	}

	// non-string key -> status NON_STRING, nil value
	if out[3].Status != KeyValueStatusNonString || out[3].Value != nil {
		t.Errorf("nonstring key: expected status=NON_STRING value=nil, got %+v", out[3])
	}

	// non-UTF-8 value -> status BINARY, nil value, size == byte length
	if out[4].Status != KeyValueStatusBinary || out[4].Value != nil || out[4].Size != len("\xff\xfe\x01data") {
		t.Errorf("binary key: expected status=BINARY value=nil, got %+v", out[4])
	}
}

func newValuesTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewRedisHandler(RedisConfig{EnableSensitiveTools: true})
	r.GET("/redis/databases/:database/values", h.GetKeyValues)
	return r
}

func TestGetKeyValuesSensitiveDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewRedisHandler(RedisConfig{EnableSensitiveTools: false})
	r.GET("/redis/databases/:database/values", h.GetKeyValues)

	req := httptest.NewRequest(http.MethodGet, `/redis/databases/0/values?keys=`+url.QueryEscape(`["a"]`), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (body: %s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestGetKeyValuesValidation(t *testing.T) {
	tests := []struct {
		name       string
		database   string
		keysParam  string // raw (un-encoded) value of the keys query param; "" means omit
		wantStatus int
	}{
		{"invalid database", "abc", `["a"]`, http.StatusBadRequest},
		{"malformed keys", "0", `not-json`, http.StatusBadRequest},
		{"empty keys array", "0", `[]`, http.StatusBadRequest},
		{"missing keys param", "0", "", http.StatusBadRequest},
		{"too many keys", "0", tooManyKeysJSON(21), http.StatusBadRequest},
	}

	router := newValuesTestRouter()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := "/redis/databases/" + tt.database + "/values"
			if tt.keysParam != "" {
				target += "?keys=" + url.QueryEscape(tt.keysParam)
			}
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("expected status %d, got %d (body: %s)", tt.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

func tooManyKeysJSON(n int) string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = "k" + strconv.Itoa(i)
	}
	b, _ := json.Marshal(keys)
	return string(b)
}

func TestKeyspaceDatabases(t *testing.T) {
	tests := []struct {
		name string
		info string
		want []int
	}{
		{"empty keyspace", "# Keyspace\r\n", []int{0}},
		{"databases with keys", "# Keyspace\r\ndb0:keys=10,expires=1,avg_ttl=0,subexpiry=0\r\ndb12:keys=1,expires=0,avg_ttl=0,subexpiry=0\r\ndb3:keys=2,expires=0,avg_ttl=0\r\n", []int{0, 3, 12}},
		{"database 0 without keys", "# Keyspace\r\ndb1:keys=1,expires=0,avg_ttl=0\r\n", []int{0, 1}},
		{"other lines", "# Keyspace\r\ndbx:keys=1\r\nfoo:bar\r\n", []int{0}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := keyspaceDatabases(tt.info); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("keyspaceDatabases() = %v, want %v", got, tt.want)
			}
		})
	}
}

// The README's Redis ACL allows only the commands the connector runs. Unless told not to, go-redis
// sends more on each new connection, such as CLIENT SETINFO and CLIENT MAINT_NOTIFICATIONS, and
// Redis counts each of them as an error.
func TestRedisClientHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	commands := make(chan []string, 16)
	go serveFakeRedis(listener, commands)

	host, port, _ := net.SplitHostPort(listener.Addr().String())
	client := newRedisClient(RedisConfig{Host: host, Port: port, Username: "mcp_connector", Password: "change-me"}, 3)
	if err := client.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	var got [][]string
	for command := range commands {
		got = append(got, command)
	}
	want := [][]string{
		{"hello", "3", "auth", "mcp_connector", "change-me"},
		{"select", "3"},
		{"ping"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands = %q, want %q", got, want)
	}
}

// serveFakeRedis answers one connection as Redis 7 would and passes on each command it receives,
// in lower case, until the client closes the connection.
func serveFakeRedis(listener net.Listener, commands chan<- []string) {
	defer close(commands)
	conn, err := listener.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	reader := bufio.NewReader(conn)
	for {
		command, err := readRESPCommand(reader)
		if err != nil {
			return
		}
		commands <- command
		reply := "-ERR unknown command\r\n"
		switch command[0] {
		case "hello":
			reply = "%3\r\n+server\r\n+redis\r\n+version\r\n+7.4.0\r\n+proto\r\n:3\r\n"
		case "select":
			reply = "+OK\r\n"
		case "ping":
			reply = "+PONG\r\n"
		}
		if _, err := io.WriteString(conn, reply); err != nil {
			return
		}
	}
}

// readRESPCommand reads a command as Redis clients send it: an array of bulk strings.
func readRESPCommand(reader *bufio.Reader) ([]string, error) {
	n, err := readRESPLength(reader, '*')
	if err != nil {
		return nil, err
	}
	command := make([]string, n)
	for i := range command {
		size, err := readRESPLength(reader, '$')
		if err != nil {
			return nil, err
		}
		arg := make([]byte, size+2) // the argument and \r\n
		if _, err := io.ReadFull(reader, arg); err != nil {
			return nil, err
		}
		command[i] = strings.ToLower(string(arg[:size]))
	}
	return command, nil
}

func readRESPLength(reader *bufio.Reader, prefix byte) (int, error) {
	line, err := reader.ReadString('\n')
	if err != nil {
		return 0, err
	}
	if len(line) < 3 || line[0] != prefix {
		return 0, fmt.Errorf("unexpected line %q", line)
	}
	return strconv.Atoi(strings.TrimSuffix(line[1:], "\r\n"))
}

func TestParseInfoLine(t *testing.T) {
	tests := []struct {
		line, key, value string
		ok               bool
	}{
		{"redis_version:7.4.12", "redis_version", "7.4.12", true},
		{"listener0:name=tcp,bind=*,bind=-::*,port=6379", "listener0", "name=tcp,bind=*,bind=-::*,port=6379", true},
		{"executable:/usr/local/bin/redis-server", "executable", "/usr/local/bin/redis-server", true},
		{"empty:", "empty", "", true},
		{"no colon", "", "", false},
		{":value", "", "", false},
	}
	for _, tt := range tests {
		key, value, ok := parseInfoLine(tt.line)
		if key != tt.key || value != tt.value || ok != tt.ok {
			t.Errorf("parseInfoLine(%q) = %q, %q, %v; want %q, %q, %v", tt.line, key, value, ok, tt.key, tt.value, tt.ok)
		}
	}
}
