package main

import (
	"reflect"
	"testing"

	"github.com/confluentinc/confluent-kafka-go/v2/kafka"
	"github.com/rs/zerolog"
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
