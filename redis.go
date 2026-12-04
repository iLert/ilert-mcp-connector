package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
	"github.com/rs/zerolog/log"
)

const (
	maxKeys       = 20
	maxValueBytes = 1024
)

type RedisHandler struct {
	config RedisConfig
}

func NewRedisHandler(config RedisConfig) *RedisHandler {
	return &RedisHandler{
		config: config,
	}
}

// newRedisClient returns a client for one request, which closes it.
func newRedisClient(config RedisConfig, db int) *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr:     fmt.Sprintf("%s:%s", config.Host, config.Port),
		Username: config.Username,
		Password: config.Password,
		DB:       db,
		// On each new connection, go-redis also sends CLIENT SETINFO, which the
		// ACL in the README denies, and CLIENT MAINT_NOTIFICATIONS, which
		// open-source Redis rejects. Redis would count both as errors on every
		// request.
		DisableIdentity:          true,
		MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
	})
}

func (h *RedisHandler) getClient(db int) *redis.Client {
	return newRedisClient(h.config, db)
}

func checkRedisConnection(config RedisConfig) error {
	client := newRedisClient(config, 0)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return client.Ping(ctx).Err()
}

func (h *RedisHandler) ScanKeys(c *gin.Context) {
	databaseStr := c.Param("database")
	database, err := strconv.Atoi(databaseStr)
	if err != nil {
		log.Error().Err(err).Str("database", databaseStr).Msg("Invalid database number")
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid database number"})
		return
	}

	client := h.getClient(database)
	defer client.Close()

	pattern := c.DefaultQuery("pattern", "*")
	cursorStr := c.DefaultQuery("cursor", "0")
	cursor, err := strconv.ParseUint(cursorStr, 10, 64)
	if err != nil {
		log.Error().Err(err).Str("cursor", cursorStr).Msg("Invalid cursor value")
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid cursor value"})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	batchSize := int64(250)

	keys, nextCursor, err := client.Scan(ctx, cursor, pattern, batchSize).Result()
	recordRedisOperation("scan_keys", err)
	if err != nil {
		log.Error().Err(err).Str("pattern", pattern).Int("database", database).Msg("Failed to scan Redis keys")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	c.JSON(http.StatusOK, KeysResponse{
		Keys:    keys,
		Count:   len(keys),
		Pattern: pattern,
		Cursor:  nextCursor,
		HasMore: nextCursor != 0,
	})
}

func (h *RedisHandler) GetKeyInfo(c *gin.Context) {
	databaseStr := c.Param("database")
	database, err := strconv.Atoi(databaseStr)
	if err != nil {
		log.Error().Err(err).Str("database", databaseStr).Msg("Invalid database number")
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid database number"})
		return
	}

	client := h.getClient(database)
	defer client.Close()

	key := c.Param("key")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	keyType, err := client.Type(ctx, key).Result()
	recordRedisOperation("get_key_info", err)
	if err != nil {
		log.Error().Err(err).Str("key", key).Int("database", database).Msg("Failed to get Redis key type")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	ttl, err := client.TTL(ctx, key).Result()
	if err != nil {
		log.Error().Err(err).Str("key", key).Int("database", database).Msg("Failed to get Redis key TTL")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	info := KeyInfo{
		Key:  key,
		Type: keyType,
		TTL:  int64(ttl.Seconds()),
	}

	switch keyType {
	case "list":
		length, err := client.LLen(ctx, key).Result()
		if err == nil {
			info.Size = length
		}
	case "set":
		length, err := client.SCard(ctx, key).Result()
		if err == nil {
			info.Size = length
		}
	case "zset":
		length, err := client.ZCard(ctx, key).Result()
		if err == nil {
			info.Size = length
		}
	case "hash":
		length, err := client.HLen(ctx, key).Result()
		if err == nil {
			info.Size = length
		}
	case "stream":
		length, err := client.XLen(ctx, key).Result()
		if err == nil {
			info.Size = length
		}
	}

	memory, err := client.MemoryUsage(ctx, key).Result()
	if err == nil {
		info.Size = memory
	}

	encoding, err := client.ObjectEncoding(ctx, key).Result()
	if err == nil {
		info.Encoding = encoding
	}

	c.JSON(http.StatusOK, KeyInfoResponse{Info: info})
}

func (h *RedisHandler) GetKeyValues(c *gin.Context) {
	if !h.config.EnableSensitiveTools {
		c.JSON(http.StatusForbidden, ErrorResponse{
			Error: "This endpoint is disabled in the settings",
		})
		return
	}

	databaseStr := c.Param("database")
	database, err := strconv.Atoi(databaseStr)
	if err != nil {
		log.Error().Err(err).Str("database", databaseStr).Msg("Invalid database number")
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid database number"})
		return
	}

	raw := c.Query("keys")
	var keys []string
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		log.Error().Err(err).Str("keys", raw).Msg("Invalid keys parameter")
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid keys parameter"})
		return
	}
	if len(keys) == 0 {
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid keys parameter"})
		return
	}
	if len(keys) > maxKeys {
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Too many keys (max 20)"})
		return
	}

	client := h.getClient(database)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	vals, err := client.MGet(ctx, keys...).Result()
	recordRedisOperation("get_key_values", err)
	if err != nil {
		log.Error().Err(err).Int("database", database).Msg("Failed to get Redis key values")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	// MGET returns nil for both missing keys and keys holding a non-string type.
	// Look up TYPE for the nil entries so we can distinguish "missing" from
	// "exists but non-string" (reported via skippedNonString).
	types := make([]string, len(keys))
	for i := range keys {
		if i < len(vals) && vals[i] == nil {
			if t, terr := client.Type(ctx, keys[i]).Result(); terr == nil {
				types[i] = t
			}
		}
	}

	out := buildKeyValues(keys, vals, types)
	c.JSON(http.StatusOK, ValuesResponse{Values: out})
}

func buildKeyValues(keys []string, vals []interface{}, types []string) []KeyValue {
	out := make([]KeyValue, len(keys))
	for i, key := range keys {
		kv := KeyValue{Key: key, Status: KeyValueStatusMissing}
		if i < len(vals) {
			if s, ok := vals[i].(string); ok {
				kv.Size = len(s)
				if !utf8.ValidString(s) {
					kv.Status = KeyValueStatusBinary
					out[i] = kv
					continue
				}
				if kv.Size > maxValueBytes {
					s = strings.ToValidUTF8(s[:maxValueBytes], "")
					kv.Truncated = true
				}
				kv.Value = &s
				kv.Status = KeyValueStatusOK
				out[i] = kv
				continue
			}
		}
		// value is nil: distinguish a non-string key from a missing key.
		if i < len(types) && types[i] != "" && types[i] != "none" {
			kv.Status = KeyValueStatusNonString
		}
		out[i] = kv
	}
	return out
}

func (h *RedisHandler) GetMetrics(c *gin.Context) {
	client := h.getClient(0)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	metrics := RedisMetrics{}

	infoStr, err := client.Info(ctx).Result()
	recordRedisOperation("get_metrics", err)
	if err != nil {
		log.Error().Err(err).Msg("Failed to get Redis INFO")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	lines := splitString(infoStr, "\n")
	currentSection := ""

	for _, line := range lines {
		trimmed := trimSpace(line)
		if trimmed == "" {
			continue
		}

		if len(trimmed) > 0 && trimmed[0] == '#' {
			sectionName := trimSpace(trimmed[1:])
			if sectionName != "" {
				currentSection = sectionName
			}
			continue
		}

		if key, value, ok := parseInfoLine(trimmed); ok {
			switch currentSection {
			case "Server":
				if metrics.Server == nil {
					metrics.Server = make(map[string]string)
				}
				metrics.Server[key] = value
			case "Memory":
				if metrics.Memory == nil {
					metrics.Memory = make(map[string]string)
				}
				metrics.Memory[key] = value
			case "Stats":
				if metrics.Stats == nil {
					metrics.Stats = make(map[string]string)
				}
				metrics.Stats[key] = value
			case "Clients":
				if metrics.Clients == nil {
					metrics.Clients = make(map[string]string)
				}
				metrics.Clients[key] = value
			case "Persistence":
				if metrics.Persistence == nil {
					metrics.Persistence = make(map[string]string)
				}
				metrics.Persistence[key] = value
			case "Replication":
				if metrics.Replication == nil {
					metrics.Replication = make(map[string]string)
				}
				metrics.Replication[key] = value
			case "CPU":
				if metrics.CPU == nil {
					metrics.CPU = make(map[string]string)
				}
				metrics.CPU[key] = value
			case "Keyspace":
				if metrics.Keyspace == nil {
					metrics.Keyspace = make(map[string]string)
				}
				metrics.Keyspace[key] = value
			}
		}
	}

	c.JSON(http.StatusOK, metrics)
}

func (h *RedisHandler) GetInfo(c *gin.Context) {
	client := h.getClient(0)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	infoStr, err := client.Info(ctx).Result()
	recordRedisOperation("get_info", err)
	if err != nil {
		log.Error().Err(err).Msg("Failed to get Redis INFO")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	infoMap := make(map[string]string)
	lines := splitString(infoStr, "\n")
	for _, line := range lines {
		trimmed := trimSpace(line)
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		if key, value, ok := parseInfoLine(trimmed); ok {
			infoMap[key] = value
		}
	}

	c.JSON(http.StatusOK, RedisInfoResponse{Info: infoMap})
}

// parseInfoLine splits an INFO line into its field and value at the first
// colon only, since values can contain colons, as in listener0's bind=-::*.
func parseInfoLine(line string) (key, value string, ok bool) {
	key, value, found := strings.Cut(line, ":")
	key = strings.TrimSpace(key)
	if !found || key == "" {
		return "", "", false
	}
	return key, strings.TrimSpace(value), true
}

func (h *RedisHandler) GetDatabases(c *gin.Context) {
	client := h.getClient(0)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	configMap, err := client.ConfigGet(ctx, "databases").Result()
	if err != nil {
		// CONFIG is often not permitted (ACLs, managed services): list the databases that hold keys.
		log.Debug().Err(err).Msg("CONFIG command not available, using the databases in INFO keyspace")
		keyspace, err := client.Info(ctx, "keyspace").Result()
		recordRedisOperation("get_databases", err)
		if err != nil {
			log.Error().Err(err).Msg("Failed to get Redis INFO keyspace")
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}
		c.JSON(http.StatusOK, RedisDatabasesResponse{Databases: keyspaceDatabases(keyspace)})
		return
	}
	recordRedisOperation("get_databases", nil)

	databases := []int{}
	if dbCountStr, ok := configMap["databases"]; ok {
		if dbCount, err := strconv.Atoi(dbCountStr); err == nil {
			for i := 0; i < dbCount; i++ {
				databases = append(databases, i)
			}
		}
	}

	if len(databases) == 0 {
		databases = []int{0}
	}

	c.JSON(http.StatusOK, RedisDatabasesResponse{Databases: databases})
}

// keyspaceDatabases returns the numbers of the databases listed in the keyspace section of INFO,
// which only lists databases that hold keys, plus database 0.
func keyspaceDatabases(info string) []int {
	databases := []int{0}
	for _, line := range strings.Split(info, "\n") {
		name, _, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found || !strings.HasPrefix(name, "db") {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(name, "db")); err == nil && n > 0 {
			databases = append(databases, n)
		}
	}
	sort.Ints(databases)
	return databases
}
