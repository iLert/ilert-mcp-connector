package main

import (
	"bytes"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/confluentinc/confluent-kafka-go/v2/kafka"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestBuildKafkaConfigMapDisablesTopicAutoCreation(t *testing.T) {
	configMap := buildKafkaConfigMap(KafkaConfig{Brokers: []string{"localhost:9092"}, ClientID: "test"}, 1000)
	if got, ok := configMap["allow.auto.create.topics"]; !ok || got != false {
		t.Fatalf("allow.auto.create.topics = %v (set: %v), want false", got, ok)
	}
}

func TestBuildKafkaConfigMapForwardsLogs(t *testing.T) {
	configMap := buildKafkaConfigMap(KafkaConfig{Brokers: []string{"localhost:9092"}, ClientID: "test"}, 1000)
	if got := configMap["go.logs.channel.enable"]; got != true {
		t.Errorf("go.logs.channel.enable = %v, want true", got)
	}
	if got, ok := configMap["go.logs.channel"].(chan kafka.LogEvent); !ok || got != kafkaLogChan {
		t.Errorf("go.logs.channel = %v, want kafkaLogChan", configMap["go.logs.channel"])
	}
}

// lockedBuffer is a bytes.Buffer that the log goroutine and the test can use at the same time.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

var (
	kafkaTestLog     = &lockedBuffer{}
	kafkaTestLogOnce sync.Once
)

// The admin clients and the lag endpoint's consumer write their librdkafka log lines through the
// connector's logger. Nothing listens on 127.0.0.1:1, so librdkafka logs the failed connections.
func TestKafkaClientLogsReachTheLogger(t *testing.T) {
	// Set once and never restored: the log goroutine may still be writing lines of closed clients,
	// also from an earlier run of this test with -count.
	kafkaTestLogOnce.Do(func() { log.Logger = zerolog.New(kafkaTestLog) })
	start := len(kafkaTestLog.String())
	config := KafkaConfig{Brokers: []string{"127.0.0.1:1"}, ClientID: "log-test"}

	adminConfig := buildKafkaConfigMap(config, 1000)
	admin, err := kafka.NewAdminClient(&adminConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	consumerConfig := buildKafkaConfigMap(config, 1000)
	consumerConfig["group.id"] = "log-test"
	consumerConfig["enable.auto.commit"] = false
	consumer, err := kafka.NewConsumer(&consumerConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()

	deadline := time.Now().Add(15 * time.Second)
	for {
		lines := kafkaTestLog.String()[start:]
		if strings.Contains(lines, "#producer-") && strings.Contains(lines, "#consumer-") {
			if !strings.Contains(lines, `"component":"librdkafka"`) {
				t.Errorf("librdkafka lines without the component field:\n%s", lines)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no librdkafka lines from both the admin client (#producer-) and the consumer (#consumer-) within 15 seconds:\n%s", lines)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestKafkaLogLevel(t *testing.T) {
	want := map[int]zerolog.Level{
		0: zerolog.ErrorLevel, // emergency: logged, but never ends the connector
		2: zerolog.ErrorLevel,
		3: zerolog.ErrorLevel,
		4: zerolog.WarnLevel,
		5: zerolog.InfoLevel,
		6: zerolog.InfoLevel,
		7: zerolog.DebugLevel,
	}
	for level, w := range want {
		if got := kafkaLogLevel(level); got != w {
			t.Errorf("kafkaLogLevel(%d) = %v, want %v", level, got, w)
		}
	}
}

func TestBuildConsumerLag(t *testing.T) {
	// Separate string variables, so the topics in the committed offsets and in the ListOffsets result
	// are different pointers, as they are when they come from librdkafka.
	orders, ordersResult := "orders", "orders"
	payments, paymentsResult := "payments", "payments"

	committed := []kafka.TopicPartition{
		{Topic: &orders, Partition: 1, Offset: 0},
		{Topic: &orders, Partition: 0, Offset: 10},
		{Topic: &orders, Partition: 2, Offset: 50},                    // ahead of the high watermark: lag 0
		{Topic: &payments, Partition: 0, Offset: kafka.OffsetInvalid}, // never committed by the group
	}
	highWaterMarks := map[kafka.TopicPartition]kafka.ListOffsetsResultInfo{
		{Topic: &ordersResult, Partition: 0}:   {Offset: 30},
		{Topic: &ordersResult, Partition: 1}:   {Offset: 0},
		{Topic: &ordersResult, Partition: 2}:   {Offset: 40},
		{Topic: &paymentsResult, Partition: 0}: {Offset: 20},
	}

	got := buildConsumerLag(committed, highWaterMarks)
	want := []ConsumerLagInfo{
		{Topic: "orders", Partition: 0, CurrentOffset: 10, HighWaterMark: 30, Lag: 20},
		{Topic: "orders", Partition: 1, CurrentOffset: 0, HighWaterMark: 0, Lag: 0},
		{Topic: "orders", Partition: 2, CurrentOffset: 50, HighWaterMark: 40, Lag: 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildConsumerLag() = %+v, want %+v", got, want)
	}
}
