package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"regexp/syntax"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/b92c/gowatch/pkg/metrics"
)

// Accepted ranges for user supplied values.
const (
	minRefreshInterval      = 500 * time.Millisecond
	minTailLines            = 1
	maxTailLines            = 5000
	minHistoryPoints        = 10
	maxHistoryPoints        = 3600
	maxLayoutHeight         = 100
	minMaxConcurrency       = 1
	maxMaxConcurrency       = 128
	minExecTimeout          = time.Second
	maxExecTimeout          = 10 * time.Minute
	minStopTimeout          = time.Second
	maxStopTimeout          = 5 * time.Minute
	maxAlertPatternLength   = 512
	maxAlertPatternASTDepth = 32
	maxAlertPatternASTNodes = 512
	maxAlertPatternProgInst = 1000
	minMCPCacheTTL          = 0 * time.Second
	maxMCPCacheTTL          = 60 * time.Second
	minMCPMaxLogLines       = 1
	maxMCPMaxLogLines       = 500
	minMCPMaxResponseBytes  = 4096
	maxMCPMaxResponseBytes  = 1048576
)

var awsRegionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)

// Accepted spellings of aws.enabled.
const (
	awsEnabledAuto  = "auto"
	awsEnabledTrue  = "true"
	awsEnabledFalse = "false"
)

// Validate checks every value and reports all problems at once.
func (c *Config) Validate() error {
	var errs []error

	if c.RefreshInterval < minRefreshInterval {
		errs = append(errs, fmt.Errorf("refresh_interval must be at least %s, got %s", minRefreshInterval, c.RefreshInterval))
	}
	if c.Logs.TailLines < minTailLines || c.Logs.TailLines > maxTailLines {
		errs = append(errs, fmt.Errorf("logs.tail_lines must be between %d and %d, got %d", minTailLines, maxTailLines, c.Logs.TailLines))
	}
	if c.History.MaxPoints < minHistoryPoints || c.History.MaxPoints > maxHistoryPoints {
		errs = append(errs, fmt.Errorf("history.max_points must be between %d and %d, got %d", minHistoryPoints, maxHistoryPoints, c.History.MaxPoints))
	}
	if _, ok := parseMinLogLevel(c.Filters.MinLogLevelName); !ok {
		errs = append(errs, fmt.Errorf("filters.min_log_level must be info, warn or error (or empty), got %q", c.Filters.MinLogLevelName))
	}
	if !validAWSEnabled(c.AWS.Enabled) {
		errs = append(errs, fmt.Errorf("aws.enabled must be auto, true or false, got %q", c.AWS.Enabled))
	}
	if reg := strings.TrimSpace(c.AWS.Region); reg != "" && !awsRegionPattern.MatchString(reg) {
		errs = append(errs, fmt.Errorf("aws.region must match standard AWS region format (e.g. us-east-1), got %q", c.AWS.Region))
	}
	if ep := strings.TrimSpace(c.AWS.EndpointURL); ep != "" {
		if err := validateHTTPURL("aws.endpoint_url", ep); err != nil {
			errs = append(errs, err)
		}
	}
	errs = append(errs, c.Alerts.validate()...)
	errs = append(errs, c.Tracing.validate()...)
	errs = append(errs, c.Layout.validate()...)
	errs = append(errs, c.Performance.validate(c.RefreshInterval)...)
	errs = append(errs, c.Management.validate()...)
	errs = append(errs, c.MCP.validate()...)
	errs = append(errs, validateHosts(c.Hosts)...)

	return errors.Join(errs...)
}

func (m ManagementConfig) validate() []error {
	var errs []error
	if m.ExecTimeout < minExecTimeout || m.ExecTimeout > maxExecTimeout {
		errs = append(errs, fmt.Errorf("management.exec_timeout must be between %s and %s, got %s", minExecTimeout, maxExecTimeout, m.ExecTimeout))
	}
	if m.StopTimeout < minStopTimeout || m.StopTimeout > maxStopTimeout {
		errs = append(errs, fmt.Errorf("management.stop_timeout must be between %s and %s, got %s", minStopTimeout, maxStopTimeout, m.StopTimeout))
	}
	shell := strings.TrimSpace(m.DefaultShell)
	if shell == "" || !strings.HasPrefix(shell, "/") || hasWhitespaceOrControl(shell) {
		errs = append(errs, fmt.Errorf("management.default_shell must be an absolute path without whitespace or control characters, got %q", m.DefaultShell))
	}
	return errs
}

func (m MCPConfig) validate() []error {
	var errs []error
	switch strings.ToLower(strings.TrimSpace(m.Transport)) {
	case "stdio", "http":
	default:
		errs = append(errs, fmt.Errorf("mcp.transport must be stdio or http, got %q", m.Transport))
	}
	if _, _, err := net.SplitHostPort(m.Address); err != nil {
		errs = append(errs, fmt.Errorf("mcp.address must be a valid host:port, got %q: %w", m.Address, err))
	}
	if m.MaxLogLines < minMCPMaxLogLines || m.MaxLogLines > maxMCPMaxLogLines {
		errs = append(errs, fmt.Errorf("mcp.max_log_lines must be between %d and %d, got %d", minMCPMaxLogLines, maxMCPMaxLogLines, m.MaxLogLines))
	}
	if m.MaxResponseBytes < minMCPMaxResponseBytes || m.MaxResponseBytes > maxMCPMaxResponseBytes {
		errs = append(errs, fmt.Errorf("mcp.max_response_bytes must be between %d and %d, got %d", minMCPMaxResponseBytes, maxMCPMaxResponseBytes, m.MaxResponseBytes))
	}
	if m.CacheTTL < minMCPCacheTTL || m.CacheTTL > maxMCPCacheTTL {
		errs = append(errs, fmt.Errorf("mcp.cache_ttl must be between %s and %s, got %s", minMCPCacheTTL, maxMCPCacheTTL, m.CacheTTL))
	}
	return errs
}

func hasWhitespaceOrControl(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validateHosts(hosts []HostConfig) []error {
	var errs []error
	seen := make(map[string]struct{}, len(hosts))
	for i, h := range hosts {
		name := strings.TrimSpace(h.Name)
		if name == "" {
			errs = append(errs, fmt.Errorf("hosts[%d].name must not be empty", i))
		} else if _, exists := seen[name]; exists {
			errs = append(errs, fmt.Errorf("hosts[%d].name %q is duplicated; host names must be unique", i, name))
		} else {
			seen[name] = struct{}{}
		}
		if strings.TrimSpace(h.Address) == "" {
			errs = append(errs, fmt.Errorf("hosts[%d].address must not be empty", i))
		}
	}
	return errs
}

func (p PerformanceConfig) validate(refreshInterval time.Duration) []error {
	var errs []error
	if p.MaxConcurrency < minMaxConcurrency || p.MaxConcurrency > maxMaxConcurrency {
		errs = append(errs, fmt.Errorf("performance.max_concurrency must be between %d and %d, got %d", minMaxConcurrency, maxMaxConcurrency, p.MaxConcurrency))
	}
	if p.MaxRefreshInterval < refreshInterval {
		errs = append(errs, fmt.Errorf("performance.max_refresh_interval (%s) must be at least refresh_interval (%s)", p.MaxRefreshInterval, refreshInterval))
	}
	return errs
}

func (t TracingConfig) validate() []error {
	var errs []error
	if t.SamplingRate != nil && (math.IsNaN(*t.SamplingRate) || *t.SamplingRate < 0 || *t.SamplingRate > 1) {
		errs = append(errs, fmt.Errorf("tracing.sampling_rate must be between 0 and 1, got %g", *t.SamplingRate))
	}
	if t.Exporter.Format != "" {
		switch strings.ToLower(strings.TrimSpace(t.Exporter.Format)) {
		case "otlp", "jaeger", "gowatch":
		default:
			errs = append(errs, fmt.Errorf("tracing.exporter.format must be otlp, jaeger or gowatch, got %q", t.Exporter.Format))
		}
	}
	if t.Exporter.Enabled && strings.TrimSpace(t.Exporter.Endpoint) == "" {
		errs = append(errs, errors.New("tracing.exporter.endpoint must be set when tracing.exporter.enabled is true"))
	}
	if ep := strings.TrimSpace(t.Exporter.Endpoint); ep != "" {
		if err := validateHTTPURL("tracing.exporter.endpoint", ep); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// validate checks the panel heights. They are relative weights: 0 means "not
// set" and counts as 1, so only negative or absurdly large values are errors.
// The upper bound keeps the sum of the weights far from integer overflow.
func (l LayoutConfig) validate() []error {
	var errs []error
	for _, panel := range []struct {
		name   string
		height int
	}{
		{name: "services", height: l.Services.Height},
		{name: "resources", height: l.Resources.Height},
		{name: "logs", height: l.Logs.Height},
	} {
		if panel.height < 0 || panel.height > maxLayoutHeight {
			errs = append(errs, fmt.Errorf("layout.%s.height must be between 1 and %d (0 or omitted means 1), got %d", panel.name, maxLayoutHeight, panel.height))
		}
	}
	return errs
}

func (a AlertsConfig) validate() []error {
	defaults := defaultRulesByKey()
	known := strings.Join(sortedKeys(defaults), ", ")

	ids := make([]string, 0, len(a.RuleOverrides))
	for id := range a.RuleOverrides {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var errs []error
	for _, id := range ids {
		base, isBuiltin := defaults[id]
		if !isBuiltin {
			errs = append(errs, fmt.Errorf("alerts.rules.%s: unknown rule ID (known: %s)", id, known))
			continue
		}

		o := a.RuleOverrides[id]
		if o.Severity != "" {
			if _, ok := parseSeverity(o.Severity); !ok {
				errs = append(errs, fmt.Errorf("alerts.rules.%s.severity must be %s or %s, got %q", id, severityWarn, severityCrit, o.Severity))
			}
		}
		if o.ConsecutiveHits != nil && *o.ConsecutiveHits < 1 {
			errs = append(errs, fmt.Errorf("alerts.rules.%s.consecutive_hits must be at least 1, got %d", id, *o.ConsecutiveHits))
		}
		if o.Pattern != nil && *o.Pattern != "" {
			if err := validateAlertPattern(*o.Pattern); err != nil {
				errs = append(errs, fmt.Errorf("alerts.rules.%s.pattern %w", id, err))
			}
		}
		validNumbers := true
		for _, field := range []struct {
			value *float64
			name  string
		}{{value: o.Threshold, name: "threshold"}, {value: o.Hysteresis, name: "hysteresis"}} {
			if field.value != nil && (math.IsNaN(*field.value) || math.IsInf(*field.value, 0) || *field.value < 0) {
				errs = append(errs, fmt.Errorf("alerts.rules.%s.%s must be a finite number >= 0, got %g", id, field.name, *field.value))
				validNumbers = false
			}
		}
		// Only an explicit hysteresis is checked. When just the threshold is
		// overridden, Rules lowers the built-in hysteresis to match.
		if o.Hysteresis != nil && validNumbers {
			threshold := base.Threshold
			if o.Threshold != nil {
				threshold = *o.Threshold
			}
			if *o.Hysteresis > threshold {
				errs = append(errs, fmt.Errorf("alerts.rules.%s.hysteresis (%g) must not exceed threshold (%g)", id, *o.Hysteresis, threshold))
			}
		}
	}
	for _, u := range []struct {
		field string
		value string
	}{
		{"alerts.notifications.webhook_url", a.Notifications.WebhookURL},
		{"alerts.notifications.slack_webhook_url", a.Notifications.SlackWebhookURL},
		{"alerts.notifications.discord_webhook_url", a.Notifications.DiscordWebhookURL},
		{"alerts.notifications.teams_webhook_url", a.Notifications.TeamsWebhookURL},
		{"alerts.notifications.pagerduty_endpoint", a.Notifications.PagerDutyEndpoint},
		{"alerts.notifications.sns_endpoint_url", a.Notifications.SNSEndpointURL},
	} {
		if trimmed := strings.TrimSpace(u.value); trimmed != "" {
			if err := validateHTTPURL(u.field, trimmed); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if from := strings.TrimSpace(a.Notifications.SMTP.From); from != "" {
		if strings.ContainsAny(from, "\r\n") {
			errs = append(errs, errors.New("alerts.notifications.smtp.from must not contain CR or LF"))
		} else if _, err := mail.ParseAddress(from); err != nil {
			errs = append(errs, fmt.Errorf("alerts.notifications.smtp.from is invalid: %w", err))
		}
	}
	for i, rcpt := range a.Notifications.SMTP.To {
		if strings.ContainsAny(rcpt, "\r\n") {
			errs = append(errs, fmt.Errorf("alerts.notifications.smtp.to[%d] must not contain CR or LF", i))
			continue
		}
		if _, err := mail.ParseAddress(strings.TrimSpace(rcpt)); err != nil {
			errs = append(errs, fmt.Errorf("alerts.notifications.smtp.to[%d] is invalid: %w", i, err))
		}
	}
	if a.Notifications.SMTP.Host != "" {
		if strings.ContainsAny(a.Notifications.SMTP.Host, "\r\n") {
			errs = append(errs, errors.New("alerts.notifications.smtp.host must not contain CR or LF"))
		}
		if a.Notifications.SMTP.Port < 1 || a.Notifications.SMTP.Port > 65535 {
			errs = append(errs, fmt.Errorf("alerts.notifications.smtp.port must be between 1 and 65535, got %d", a.Notifications.SMTP.Port))
		}
		if len(a.Notifications.SMTP.To) == 0 {
			errs = append(errs, errors.New("alerts.notifications.smtp.to must list at least one recipient"))
		}
	}
	return errs
}

func validateAlertPattern(pattern string) error {
	if len(pattern) > maxAlertPatternLength {
		return fmt.Errorf("must be at most %d bytes, got %d", maxAlertPatternLength, len(pattern))
	}
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return fmt.Errorf("is not a valid regular expression: %w", err)
	}
	nodes := 0
	if _, err := measureRegexAST(re, 1, &nodes); err != nil {
		return err
	}
	prog, err := syntax.Compile(re.Simplify())
	if err != nil {
		return fmt.Errorf("is not a valid regular expression: %w", err)
	}
	if len(prog.Inst) > maxAlertPatternProgInst {
		return fmt.Errorf("is too complex (%d compiled instructions, max %d)", len(prog.Inst), maxAlertPatternProgInst)
	}
	if _, err := regexp.Compile("(?i)" + pattern); err != nil {
		return fmt.Errorf("is not a valid regular expression: %w", err)
	}
	return nil
}

func measureRegexAST(re *syntax.Regexp, depth int, nodes *int) (int, error) {
	if re == nil {
		return 0, nil
	}
	if depth > maxAlertPatternASTDepth {
		return 0, fmt.Errorf("exceeds maximum regex nesting depth of %d", maxAlertPatternASTDepth)
	}
	*nodes++
	if *nodes > maxAlertPatternASTNodes {
		return 0, fmt.Errorf("exceeds maximum regex AST node count of %d", maxAlertPatternASTNodes)
	}

	subCost := 0
	for _, sub := range re.Sub {
		c, err := measureRegexAST(sub, depth+1, nodes)
		if err != nil {
			return 0, err
		}
		subCost += c
		if subCost > maxAlertPatternProgInst {
			return 0, fmt.Errorf("exceeds maximum regex complexity (%d)", maxAlertPatternProgInst)
		}
	}

	cost := 1 + subCost
	if re.Op == syntax.OpRepeat {
		repeat := re.Max
		if repeat < 0 {
			repeat = re.Min
		}
		if repeat < 1 {
			repeat = 1
		}
		base := max(subCost, 1)
		if repeat > maxAlertPatternProgInst/base {
			return 0, fmt.Errorf("exceeds maximum regex complexity (%d)", maxAlertPatternProgInst)
		}
		cost = 1 + repeat*base
		if cost > maxAlertPatternProgInst {
			return 0, fmt.Errorf("exceeds maximum regex complexity (%d)", maxAlertPatternProgInst)
		}
	}
	return cost, nil
}

func validateHTTPURL(field, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be a valid http:// or https:// URL", field)
	}
	return nil
}

// MinLogLevel returns the configured minimum log level, or
// metrics.LogLevelUnknown (no filtering) when it is empty or invalid.
func (f FiltersConfig) MinLogLevel() metrics.LogLevel {
	level, _ := parseMinLogLevel(f.MinLogLevelName)
	return level
}

func parseMinLogLevel(s string) (metrics.LogLevel, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return metrics.LogLevelUnknown, true
	case "info":
		return metrics.LogLevelInfo, true
	case "warn":
		return metrics.LogLevelWarn, true
	case "error":
		return metrics.LogLevelError, true
	}
	return metrics.LogLevelUnknown, false
}

// EnabledOverride maps aws.enabled to a tri-state: nil for "auto" (detect from
// the environment), otherwise a pointer to the forced value.
func (a AWSConfig) EnabledOverride() *bool {
	var forced bool
	switch strings.ToLower(strings.TrimSpace(a.Enabled)) {
	case awsEnabledTrue:
		forced = true
	case awsEnabledFalse:
		forced = false
	default:
		return nil
	}
	return &forced
}

func validAWSEnabled(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", awsEnabledAuto, awsEnabledTrue, awsEnabledFalse:
		return true
	}
	return false
}
