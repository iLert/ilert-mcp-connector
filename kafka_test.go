package main

import "testing"

func TestBuildKafkaConfigMapDisablesTopicAutoCreation(t *testing.T) {
	configMap := buildKafkaConfigMap(KafkaConfig{Brokers: []string{"localhost:9092"}, ClientID: "test"}, 1000)
	if got, ok := configMap["allow.auto.create.topics"]; !ok || got != false {
		t.Fatalf("allow.auto.create.topics = %v (set: %v), want false", got, ok)
	}
}
