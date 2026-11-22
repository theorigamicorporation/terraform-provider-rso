// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// messaging holds queues, topics and what hangs off them, plus scheduled
// jobs, bucket notifications, labels and roles.
type messaging struct {
	Queues        map[string]bool
	Topics        map[string]bool
	Subscriptions map[string]map[string]any // by id
	Credentials   map[string]bool
	Webhooks      map[string]map[string]any // by name
	Messages      map[string]map[string]any // scheduled messages, by name
	Jobs          map[string]map[string]any // scheduled jobs, by name
	Notifications map[string]map[string]any // bucket notifications, by id
	Labels        map[string]map[string]string
	Roles         map[string]map[string]any
	nextID        int
}

func newMessaging() messaging {
	return messaging{
		Queues: map[string]bool{}, Topics: map[string]bool{}, Subscriptions: map[string]map[string]any{},
		Credentials: map[string]bool{}, Webhooks: map[string]map[string]any{}, Messages: map[string]map[string]any{},
		Jobs: map[string]map[string]any{}, Notifications: map[string]map[string]any{},
		Labels: map[string]map[string]string{}, Roles: map[string]map[string]any{},
	}
}

var objectName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// validName is the platform's rule for queue-like names.
func validName(name string) bool {
	return len(name) <= 50 && objectName.MatchString(name) && !strings.HasPrefix(name, "rso-")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func strOf(m map[string]any, k string) string { x, _ := m[k].(string); return x }

// orNil turns an absent or empty string into JSON null.
func orNil(m map[string]any, k string) any {
	if s := strOf(m, k); s != "" {
		return s
	}
	return nil
}

func (s *Server) named(set map[string]bool) []map[string]any {
	out := []map[string]any{}
	for _, name := range sortedKeys(set) {
		out = append(out, map[string]any{"name": name, "status": "READY", "statusReason": nil})
	}
	return out
}

func subscriptionJSON(sub map[string]any) map[string]any {
	return map[string]any{
		"id": sub["id"], "topic": sub["topic"], "filter": sub["filter"], "status": "READY", "statusReason": nil,
		"target": map[string]any{"queue": sub["queue"]},
	}
}

func webhookJSON(w map[string]any) map[string]any {
	enabled, _ := w["enabled"].(bool)
	return map[string]any{
		"name": w["name"], "topic": orNil(w, "topic"), "filter": orNil(w, "filter"), "queue": orNil(w, "queue"),
		"url": w["url"], "enabled": enabled, "deadLetterQueue": fmt.Sprintf("rso-wh-%s-dead", w["name"]),
	}
}

// handleMessaging answers the operations of this file; false means the
// request is for something else.
func (s *Server) handleMessaging(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	m := &s.messaging
	name := strOf(v, "name")
	switch {
	// ---- queues and topics
	case has("createQueue"), has("createTopic"):
		set, key := m.Queues, "createQueue"
		if _, isTopic := s.lastOp("createTopic"); isTopic {
			set, key = m.Topics, "createTopic"
		}
		switch {
		case !validName(name):
			gqlError(w, "VALIDATION_ERROR", "name: lowercase letters, digits and single dashes, at most 50 characters")
		case set[name]:
			gqlError(w, "CONFLICT", name+" already exists")
		default:
			set[name] = true
			data(w, map[string]any{key: map[string]any{"name": name, "status": "READY"}})
		}
	case has("deleteQueue"):
		if !m.Queues[name] {
			gqlError(w, "NOT_FOUND", "Queue "+name+" not found")
			return true
		}
		delete(m.Queues, name)
		data(w, map[string]any{"deleteQueue": true})
	case has("deleteTopic"):
		if !m.Topics[name] {
			gqlError(w, "NOT_FOUND", "Topic "+name+" not found")
			return true
		}
		delete(m.Topics, name)
		data(w, map[string]any{"deleteTopic": true})
	case has("queues"):
		data(w, map[string]any{"queues": s.named(m.Queues)})
	case has("topics"):
		data(w, map[string]any{"topics": s.named(m.Topics)})
	case has("queuesInfo"):
		data(w, map[string]any{"queuesInfo": map[string]any{
			"available": true, "httpEndpoint": s.URL + "/queues/v1", "amqpHost": "broker.example.internal",
			"amqpPort": 5672, "vhost": "tenant-acme",
		}})

	// ---- subscriptions
	case has("createTopicSubscription"):
		topic, queue, filter := strOf(input, "topic"), strOf(input, "queue"), strOf(input, "filter")
		if filter == "" {
			filter = "#"
		}
		if !m.Topics[topic] && topic != "rso-events" {
			gqlError(w, "NOT_FOUND", "Topic "+topic+" not found")
			return true
		}
		if !m.Queues[queue] {
			gqlError(w, "NOT_FOUND", "Queue "+queue+" not found")
			return true
		}
		m.nextID++
		id := fmt.Sprintf("%012x", m.nextID)
		sub := map[string]any{"id": id, "topic": topic, "queue": queue, "filter": filter}
		m.Subscriptions[id] = sub
		data(w, map[string]any{"createTopicSubscription": subscriptionJSON(sub)})
	case has("deleteTopicSubscription"):
		id := strOf(v, "id")
		if _, ok := m.Subscriptions[id]; !ok {
			gqlError(w, "NOT_FOUND", "Subscription not found")
			return true
		}
		delete(m.Subscriptions, id)
		data(w, map[string]any{"deleteTopicSubscription": true})
	case has("topicSubscriptions"):
		out := []map[string]any{}
		for _, id := range sortedKeys(m.Subscriptions) {
			sub := m.Subscriptions[id]
			if topic := strOf(v, "topic"); topic == "" || topic == sub["topic"] {
				out = append(out, subscriptionJSON(sub))
			}
		}
		data(w, map[string]any{"topicSubscriptions": out})

	// ---- AMQP credentials
	case has("createQueueCredential"):
		if m.Credentials[name] {
			gqlError(w, "CONFLICT", "Credential "+name+" already exists")
			return true
		}
		m.Credentials[name] = true
		user := "tenant-acme-" + name
		data(w, map[string]any{"createQueueCredential": map[string]any{
			"name": name, "username": user, "password": "fake-password-" + name, "host": "broker.example.internal",
			"port": 5672, "vhost": "tenant-acme",
			"uri": "amqp://" + user + ":fake-password-" + name + "@broker.example.internal:5672/tenant-acme",
		}})
	case has("deleteQueueCredential"):
		delete(m.Credentials, name)
		data(w, map[string]any{"deleteQueueCredential": true})
	case has("queueCredentials"):
		data(w, map[string]any{"queueCredentials": s.named(m.Credentials)})

	// ---- webhooks
	case has("createQueueWebhook"):
		hookName, url := strOf(input, "name"), strOf(input, "url")
		topic, queue := strOf(input, "topic"), strOf(input, "queue")
		switch {
		case (topic == "") == (queue == ""):
			gqlError(w, "VALIDATION_ERROR", "Give exactly one of topic and queue")
		case !strings.HasPrefix(url, "https://"):
			gqlError(w, "VALIDATION_ERROR", "The URL must use https")
		case m.Webhooks[hookName] != nil:
			gqlError(w, "CONFLICT", "Webhook "+hookName+" already exists")
		default:
			hook := map[string]any{"name": hookName, "topic": topic, "queue": queue, "filter": strOf(input, "filter"),
				"url": url, "enabled": true, "secret": strOf(input, "secret"), "headers": input["headers"]}
			m.Webhooks[hookName] = hook
			data(w, map[string]any{"createQueueWebhook": webhookJSON(hook)})
		}
	case has("updateQueueWebhook"):
		hook := m.Webhooks[strOf(input, "name")]
		if hook == nil {
			gqlError(w, "NOT_FOUND", "Webhook not found")
			return true
		}
		for _, k := range []string{"url", "secret", "headers", "enabled"} {
			if val, ok := input[k]; ok {
				hook[k] = val
			}
		}
		data(w, map[string]any{"updateQueueWebhook": webhookJSON(hook)})
	case has("deleteQueueWebhook"):
		delete(m.Webhooks, name)
		data(w, map[string]any{"deleteQueueWebhook": true})
	case has("queueWebhook"):
		if hook := m.Webhooks[name]; hook != nil {
			data(w, map[string]any{"queueWebhook": webhookJSON(hook)})
		} else {
			gqlError(w, "NOT_FOUND", "Webhook "+name+" not found")
		}

	// ---- scheduled messages
	case has("createScheduledMessage"), has("updateScheduledMessage"):
		key, isUpdate := s.lastOp("updateScheduledMessage")
		msgName := strOf(input, "name")
		_, exists := m.Messages[msgName]
		switch {
		case len(strings.Fields(strOf(input, "schedule"))) != 5:
			gqlError(w, "VALIDATION_ERROR", "schedule: a five-field cron expression is required")
		case isUpdate && !exists:
			gqlError(w, "NOT_FOUND", "Scheduled message "+msgName+" not found")
		case !isUpdate && exists:
			gqlError(w, "CONFLICT", "Scheduled message "+msgName+" already exists")
		default:
			m.Messages[msgName] = input
			data(w, map[string]any{key: map[string]any{"name": msgName}})
		}
	case has("deleteScheduledMessage"):
		delete(m.Messages, name)
		data(w, map[string]any{"deleteScheduledMessage": true})
	case has("scheduledMessage"):
		in, ok := m.Messages[name]
		if !ok {
			gqlError(w, "NOT_FOUND", "Scheduled message "+name+" not found")
			return true
		}
		enabled, set := in["enabled"].(bool)
		data(w, map[string]any{"scheduledMessage": map[string]any{
			"schedule": in["schedule"], "queue": orNil(in, "queue"), "topic": orNil(in, "topic"),
			"routingKey": orNil(in, "routingKey"), "body": in["body"], "contentType": orNil(in, "contentType"),
			"enabled": enabled || !set,
		}})

	// ---- scheduled jobs
	case has("createScheduledJob"), has("updateScheduledJob"):
		key, isUpdate := s.lastOp("updateScheduledJob")
		jobName := strOf(input, "name")
		_, exists := m.Jobs[jobName]
		switch {
		case len(strings.Fields(strOf(input, "schedule"))) != 5:
			gqlError(w, "VALIDATION_ERROR", "schedule: a five-field cron expression is required")
		case isUpdate && !exists:
			gqlError(w, "NOT_FOUND", "Scheduled job \""+jobName+"\" not found")
		case !isUpdate && exists:
			gqlError(w, "CONFLICT", "Scheduled job \""+jobName+"\" already exists")
		default:
			if _, ok := input["timeoutSeconds"]; !ok {
				input["timeoutSeconds"] = 3600
			}
			if _, ok := input["retries"]; !ok {
				input["retries"] = 1
			}
			m.Jobs[jobName] = input
			data(w, map[string]any{key: input})
		}
	case has("deleteScheduledJob"):
		delete(m.Jobs, name)
		data(w, map[string]any{"deleteScheduledJob": true})
	case has("scheduledJob"):
		if in, ok := m.Jobs[name]; ok {
			data(w, map[string]any{"scheduledJob": in})
		} else {
			gqlError(w, "NOT_FOUND", "Scheduled job \""+name+"\" not found")
		}

	// ---- bucket notifications
	case has("createBucketNotification"):
		bucket := strOf(input, "bucket")
		queue, topic := strOf(input, "queue"), strOf(input, "topic")
		switch {
		case !s.Buckets[bucket]:
			gqlError(w, "NOT_FOUND", "Bucket "+bucket+" not found")
		case (queue == "") == (topic == ""):
			gqlError(w, "VALIDATION_ERROR", "Give exactly one of queue and topic")
		case queue != "" && !m.Queues[queue]:
			gqlError(w, "NOT_FOUND", "Queue "+queue+" not found")
		case topic != "" && !m.Topics[topic]:
			gqlError(w, "NOT_FOUND", "Topic "+topic+" not found")
		default:
			m.nextID++
			id := fmt.Sprintf("bn-%d", m.nextID)
			input["id"] = id
			m.Notifications[id] = input
			data(w, map[string]any{"createBucketNotification": map[string]any{"id": id}})
		}
	case has("deleteBucketNotification"):
		delete(m.Notifications, strOf(v, "id"))
		data(w, map[string]any{"deleteBucketNotification": true})
	case has("bucketNotifications"):
		out := []map[string]any{}
		for _, id := range sortedKeys(m.Notifications) {
			n := m.Notifications[id]
			if bucket := strOf(v, "bucket"); bucket != "" && bucket != n["bucket"] {
				continue
			}
			out = append(out, map[string]any{
				"id": id, "events": n["events"], "keyPrefix": strOf(n, "keyPrefix"), "keySuffix": strOf(n, "keySuffix"),
				"queue": orNil(n, "queue"), "topic": orNil(n, "topic"), "routingKey": orNil(n, "routingKey"),
			})
		}
		data(w, map[string]any{"bucketNotifications": out})

	// ---- labels
	case has("setResourceLabels"):
		key := strOf(v, "type") + "/" + name
		labels := map[string]string{}
		items, _ := v["labels"].([]any)
		for _, item := range items {
			if kv, ok := item.(map[string]any); ok {
				labels[strOf(kv, "key")] = strOf(kv, "value")
			}
		}
		if len(labels) == 0 {
			delete(m.Labels, key)
		} else {
			m.Labels[key] = labels
		}
		data(w, map[string]any{"setResourceLabels": map[string]any{"name": name}})
	case has("resourceLabels"):
		out := []map[string]any{}
		if labels, ok := m.Labels[strOf(v, "type")+"/"+name]; ok {
			list := []map[string]any{}
			for _, k := range sortedKeys(labels) {
				list = append(list, map[string]any{"key": k, "value": labels[k]})
			}
			out = append(out, map[string]any{"name": name, "labels": list})
		}
		data(w, map[string]any{"resourceLabels": out})

	// ---- custom roles
	case has("createIamRole"), has("updateIamRole"):
		key, isUpdate := s.lastOp("updateIamRole")
		roleName := strOf(input, "name")
		_, exists := m.Roles[roleName]
		switch {
		case isUpdate && !exists:
			gqlError(w, "NOT_FOUND", "Role "+roleName+" not found")
		case !isUpdate && (exists || roleName == "viewer" || roleName == "editor" || roleName == "admin"):
			gqlError(w, "CONFLICT", "Role "+roleName+" already exists")
		default:
			m.Roles[roleName] = input
			data(w, map[string]any{key: map[string]any{"name": roleName}})
		}
	case has("deleteIamRole"):
		delete(m.Roles, name)
		data(w, map[string]any{"deleteIamRole": true})
	case has("iamRoles"):
		out := []map[string]any{{"name": "viewer", "description": "Read everything", "builtIn": true, "permissions": []string{}}}
		for _, roleName := range sortedKeys(m.Roles) {
			role := m.Roles[roleName]
			out = append(out, map[string]any{"name": roleName, "description": orNil(role, "description"),
				"builtIn": false, "permissions": role["permissions"]})
		}
		data(w, map[string]any{"iamRoles": out})
	default:
		return false
	}
	return true
}

// lastOp reports whether the last recorded operation is op, and returns the
// name to answer under: op itself, or its create counterpart.
func (s *Server) lastOp(op string) (string, bool) {
	if n := len(s.Requests); n > 0 && s.Requests[n-1] == op {
		return op, true
	}
	return "create" + strings.TrimPrefix(op, "update"), false
}
