package content

import (
	"sort"
	"strings"
)

const maxTags = 4

// topicTags are DEV tags with an active following that fit the editorial
// pillars. DEV tags are single lowercase alphanumeric words; anything else is
// either rejected by the API or lands on a tag nobody follows. Each entry was
// checked against DEV's tag feeds; add a tag here only after confirming it has
// regular posts at https://dev.to/t/<tag>.
var topicTags = map[string]bool{
	"go": true, "aws": true, "kubernetes": true, "docker": true, "postgres": true,
	"redis": true, "mongodb": true, "mysql": true, "database": true, "sql": true,
	"security": true, "observability": true, "monitoring": true, "distributedsystems": true,
	"microservices": true, "kafka": true, "grpc": true, "api": true, "networking": true,
	"concurrency": true, "testing": true, "devops": true, "cloud": true, "serverless": true,
	"terraform": true, "linux": true, "ai": true, "llm": true, "rag": true, "mcp": true,
	"opentelemetry": true, "systemdesign": true, "webassembly": true, "ebpf": true,
	"sre": true, "cicd": true, "caching": true, "logging": true, "authentication": true,
	"cryptography": true, "lambda": true, "http": true,
}

// broadTags reach a wide audience that mostly does not follow backend topics,
// so a post carries at most one.
var broadTags = map[string]bool{
	"backend": true, "architecture": true, "performance": true, "programming": true,
}

// careerTags mark career and opinion posts. They belong on LinkedIn; on DEV
// they put a post in front of readers who did not come for backend mechanics.
var careerTags = map[string]bool{
	"career": true, "careeradvice": true, "careergrowth": true, "careerdevelopment": true,
	"hiring": true, "interview": true, "interviews": true, "interviewing": true,
	"leadership": true, "engineeringleadership": true, "management": true,
	"mentoring": true, "mentorship": true, "culture": true, "teamculture": true,
	"engineeringculture": true, "teampractices": true, "engineeringphilosophy": true,
	"philosophy": true, "opinion": true, "productivity": true, "softskills": true,
}

// tagAliases maps common spellings onto the tag DEV readers actually follow.
var tagAliases = map[string]string{
	"golang": "go", "k8s": "kubernetes", "postgresql": "postgres", "mongo": "mongodb",
	"databases": "database", "otel": "opentelemetry", "wasm": "webassembly",
	"apidesign": "api", "restapi": "api", "apis": "api", "auth": "authentication",
	"rbac": "security", "jwt": "security", "mtls": "security", "appsec": "security",
	"cache": "caching", "logs": "logging", "structuredlogs": "logging",
	"tracing": "observability", "reliability": "sre", "http2": "http",
	"awslambda": "lambda", "ecs": "aws", "sqs": "aws", "s3": "aws",
	"llms": "llm", "aibackend": "ai", "toolexecution": "ai", "genai": "ai",
	"distributedsystem": "distributedsystems", "eventstreaming": "kafka",
	"zerodowntimedeployment": "devops", "containers": "docker", "systems": "linux",
	"systemssoftware": "linux", "daemondesign": "linux", "ci": "cicd",
	"memory": "performance", "profiling": "performance", "storage": "database",
	"dataintensive": "database", "idempotency": "distributedsystems",
	"backendengineering": "backend", "softwarearchitecture": "architecture",
}

// tagKey reduces a tag to the form DEV stores: lowercase letters and digits.
func tagKey(tag string) string {
	var key strings.Builder
	for _, r := range strings.ToLower(tag) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			key.WriteRune(r)
		}
	}
	return key.String()
}

// DEVTags turns free-form tags into at most four tags DEV readers follow:
// topic tags first in their original order, then at most one broad tag.
// Unknown and career tags are dropped, so the result can be empty.
func DEVTags(tags []string) []string {
	topics := make([]string, 0, maxTags)
	broad := ""
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		key := tagKey(tag)
		if alias, ok := tagAliases[key]; ok {
			key = alias
		}
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		switch {
		case topicTags[key]:
			topics = append(topics, key)
		case broadTags[key] && broad == "":
			broad = key
		}
	}
	if broad != "" {
		if len(topics) >= maxTags {
			topics = topics[:maxTags-1]
		}
		return append(topics, broad)
	}
	if len(topics) > maxTags {
		topics = topics[:maxTags]
	}
	return topics
}

// DEVSkipReason explains why a bundle must not be sent to DEV, or returns ""
// when it may go. DEV gets technical articles only: LinkedIn-only bundles,
// career and opinion posts, and posts without a single followed topic tag
// stay on the site and LinkedIn.
func DEVSkipReason(bundle Bundle) string {
	if bundle.Type == "linkedin" {
		return "it is a LinkedIn-only bundle"
	}
	if strings.TrimSpace(bundle.Article) == "" {
		return "it has no article"
	}
	for _, tag := range bundle.Tags {
		if careerTags[tagKey(tag)] {
			return "it is tagged as a career or opinion post (" + tag + ")"
		}
	}
	for _, tag := range DEVTags(bundle.Tags) {
		if topicTags[tag] {
			return ""
		}
	}
	return "none of its tags is a technical topic DEV readers follow"
}

// allowedTagList renders the allow-list for the generation prompt.
func allowedTagList(tags map[string]bool) string {
	names := make([]string, 0, len(tags))
	for tag := range tags {
		names = append(names, tag)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}
