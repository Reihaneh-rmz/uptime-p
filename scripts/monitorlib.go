package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	log "github.com/sirupsen/logrus"
)

type MonitorFile struct {
	Path     string
	App      string
	Group    string
	Monitors []Monitor
}

type Monitor struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	Method         string   `json:"method"`
	ExpectedStatus int      `json:"expected_status"`
	Interval       int      `json:"interval,omitempty"`
	RetryInterval  int      `json:"retry_interval,omitempty"`
	MaxRetries     int      `json:"max_retries,omitempty"`
	Timeout        int      `json:"timeout,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Notes          string   `json:"notes,omitempty"`
}

type MonitorPayload struct {
	App                 string   `json:"app"`
	Group               string   `json:"group"`
	Name                string   `json:"name"`
	Type                string   `json:"type"`
	URL                 string   `json:"url"`
	Method              string   `json:"method"`
	AcceptedStatusCodes []string `json:"accepted_statuscodes"`
	Interval            int      `json:"interval"`
	RetryInterval       int      `json:"retryInterval"`
	MaxRetries          int      `json:"maxretries"`
	Timeout             int      `json:"timeout"`
	Tags                []string `json:"tags"`
	Description         string   `json:"description"`
}

var validMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "HEAD": true, "OPTIONS": true,
}

func cleanScalar(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		first := value[0]
		last := value[len(value)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			return value[1 : len(value)-1]
		}
	}
	return value
}

func parseInt(value string, fallback int) int {
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(cleanScalar(value))
	if err != nil {
		return fallback
	}
	return parsed
}

func parseMonitorFile(path string) (MonitorFile, error) {
	log.WithField("path", path).Debug("parsing monitor file")
	file, err := os.Open(path)
	if err != nil {
		return MonitorFile{}, err
	}
	defer file.Close()

	result := MonitorFile{Path: path}
	var current *Monitor
	var listKey string

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		raw := scanner.Text()
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(strings.TrimSpace(raw), "#") {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		line := strings.TrimSpace(raw)

		if indent == 0 && strings.Contains(line, ":") {
			parts := strings.SplitN(line, ":", 2)
			key := strings.TrimSpace(parts[0])
			value := cleanScalar(parts[1])
			switch key {
			case "app":
				result.App = value
			case "group":
				result.Group = value
			}
			listKey = ""
			continue
		}

		if strings.HasPrefix(line, "- ") {
			item := strings.TrimSpace(strings.TrimPrefix(line, "- "))
			if indent == 2 {
				result.Monitors = append(result.Monitors, Monitor{})
				current = &result.Monitors[len(result.Monitors)-1]
				listKey = ""
				if strings.Contains(item, ":") {
					setMonitorField(current, item)
				}
				continue
			}
			if current != nil && listKey == "tags" {
				current.Tags = append(current.Tags, cleanScalar(item))
			}
			continue
		}

		if current != nil && strings.Contains(line, ":") {
			parts := strings.SplitN(line, ":", 2)
			key := strings.TrimSpace(parts[0])
			value := strings.TrimSpace(parts[1])
			if value == "" {
				listKey = key
			} else {
				setMonitorField(current, line)
				listKey = ""
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return MonitorFile{}, err
	}
	log.WithFields(log.Fields{
		"path":          path,
		"app":           result.App,
		"group":         result.Group,
		"monitor_count": len(result.Monitors),
	}).Debug("monitor file parsed")
	return result, nil
}

func setMonitorField(monitor *Monitor, line string) {
	parts := strings.SplitN(line, ":", 2)
	key := strings.TrimSpace(parts[0])
	value := cleanScalar(parts[1])
	switch key {
	case "name":
		monitor.Name = value
	case "url":
		monitor.URL = value
	case "method":
		monitor.Method = strings.ToUpper(value)
	case "expected_status":
		monitor.ExpectedStatus = parseInt(value, 0)
	case "interval":
		monitor.Interval = parseInt(value, 0)
	case "retry_interval":
		monitor.RetryInterval = parseInt(value, 0)
	case "max_retries":
		monitor.MaxRetries = parseInt(value, 0)
	case "timeout":
		monitor.Timeout = parseInt(value, 0)
	case "notes":
		monitor.Notes = value
	}
}

func loadMonitorFiles(root string) ([]MonitorFile, error) {
	log.WithField("root", root).Debug("loading monitor files")
	files := []MonitorFile{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || filepath.Ext(path) != ".yaml" || strings.Contains(path, string(filepath.Separator)+"templates"+string(filepath.Separator)) {
			return nil
		}
		parsed, err := parseMonitorFile(path)
		if err != nil {
			return err
		}
		files = append(files, parsed)
		return nil
	})
	if err == nil {
		log.WithFields(log.Fields{"root": root, "file_count": len(files)}).Info("monitor files loaded")
	}
	return files, err
}

func validateMonitorFiles(root string) []string {
	files, err := loadMonitorFiles(root)
	if err != nil {
		log.WithError(err).WithField("root", root).Error("failed to load monitor files")
		return []string{err.Error()}
	}
	errorsFound := []string{}
	for _, file := range files {
		if file.App == "" {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: missing app", file.Path))
		}
		if file.Group == "" {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: missing group", file.Path))
		}
		if len(file.Monitors) == 0 {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: monitors must be a non-empty list", file.Path))
			continue
		}
		for index, monitor := range file.Monitors {
			prefix := fmt.Sprintf("%s: monitor #%d", file.Path, index+1)
			if monitor.Name == "" {
				errorsFound = append(errorsFound, prefix+": missing name")
			}
			if monitor.URL == "" {
				errorsFound = append(errorsFound, prefix+": missing url")
			}
			if monitor.Method == "" {
				errorsFound = append(errorsFound, prefix+": missing method")
			} else if !validMethods[monitor.Method] {
				errorsFound = append(errorsFound, prefix+": unsupported method "+monitor.Method)
			}
			if monitor.ExpectedStatus == 0 {
				errorsFound = append(errorsFound, prefix+": missing expected_status")
			}
		}
	}
	if len(errorsFound) > 0 {
		log.WithField("error_count", len(errorsFound)).Warn("monitor validation found errors")
	} else {
		log.WithField("file_count", len(files)).Info("monitor validation completed")
	}
	return errorsFound
}

func toPayload(app string, group string, monitor Monitor) MonitorPayload {
	interval := monitor.Interval
	if interval == 0 {
		interval = 60
	}
	retryInterval := monitor.RetryInterval
	if retryInterval == 0 {
		retryInterval = 30
	}
	maxRetries := monitor.MaxRetries
	if maxRetries == 0 {
		maxRetries = 2
	}
	timeout := monitor.Timeout
	if timeout == 0 {
		timeout = 20
	}
	status := monitor.ExpectedStatus
	if status == 0 {
		status = 200
	}
	return MonitorPayload{
		App: app, Group: group, Name: monitor.Name, Type: "http",
		URL: monitor.URL, Method: monitor.Method,
		AcceptedStatusCodes: []string{strconv.Itoa(status)},
		Interval:            interval, RetryInterval: retryInterval,
		MaxRetries: maxRetries, Timeout: timeout,
		Tags: monitor.Tags, Description: monitor.Notes,
	}
}

func writePayload(path string, payloads []MonitorPayload) error {
	log.WithFields(log.Fields{"path": path, "monitor_count": len(payloads)}).Info("writing monitor payload")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	body, err := json.MarshalIndent(map[string][]MonitorPayload{"monitors": payloads}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0644)
}

func ensureNoValidationErrors(root string) error {
	errorsFound := validateMonitorFiles(root)
	if len(errorsFound) == 0 {
		return nil
	}
	for _, message := range errorsFound {
		log.WithField("validation_error", message).Error("monitor validation error")
		fmt.Println(" - " + message)
	}
	return errors.New("monitor validation failed")
}
