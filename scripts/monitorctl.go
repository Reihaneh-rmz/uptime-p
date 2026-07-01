package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	log "github.com/sirupsen/logrus"
)

func usage() {
	fmt.Println("Usage:")
	fmt.Println("  go run ./scripts validate [--root monitors]")
	fmt.Println("  go run ./scripts import [--root monitors] [--dry-run] [--include-todo] [--output outputs/monitors.json]")
	fmt.Println("  go run ./scripts sync [--root monitors] [--include-todo] [--output outputs/monitors.json]")
	fmt.Println("  go run ./scripts apply [--root monitors] [--include-todo]")
}

func main() {
	configureLogger()

	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "validate":
		log.WithField("command", "validate").Info("starting command")
		runValidate(os.Args[2:])
	case "import":
		log.WithField("command", "import").Info("starting command")
		runImport(os.Args[2:])
	case "sync":
		log.WithField("command", "sync").Info("starting command")
		runSync(os.Args[2:])
	case "apply":
		log.WithField("command", "apply").Info("starting command")
		runApply(os.Args[2:])
	default:
		log.WithField("command", os.Args[1]).Error("unknown command")
		usage()
		os.Exit(1)
	}
}

func configureLogger() {
	level, err := log.ParseLevel(getEnv("LOG_LEVEL", "info"))
	if err != nil {
		level = log.InfoLevel
	}
	log.SetLevel(level)
	if strings.EqualFold(getEnv("LOG_FORMAT", "json"), "text") {
		log.SetFormatter(&log.TextFormatter{FullTimestamp: true})
	} else {
		log.SetFormatter(&log.JSONFormatter{})
	}

	logFile := strings.TrimSpace(os.Getenv("LOG_FILE"))
	if logFile == "" {
		return
	}

	if dir := filepath.Dir(logFile); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.WithError(err).WithField("log_file", logFile).Error("failed to create log directory, logging to stdout only")
			return
		}
	}

	file, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.WithError(err).WithField("log_file", logFile).Error("failed to open log file, logging to stdout only")
		return
	}
	log.SetOutput(io.MultiWriter(os.Stdout, file))
}

func getEnv(key string, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func runValidate(args []string) {
	flags := flag.NewFlagSet("validate", flag.ExitOnError)
	root := flags.String("root", "monitors", "Monitor config root.")
	flags.Parse(args)

	log.WithField("root", *root).Info("validating monitor files")
	errorsFound := validateMonitorFiles(*root)
	if len(errorsFound) > 0 {
		log.WithField("error_count", len(errorsFound)).Error("monitor validation failed")
		fmt.Println("Monitor validation failed:")
		for _, message := range errorsFound {
			fmt.Println(" - " + message)
		}
		os.Exit(1)
	}
	log.Info("monitor validation passed")
	fmt.Println("Monitor validation passed.")
}

func runImport(args []string) {
	flags := flag.NewFlagSet("import", flag.ExitOnError)
	root := flags.String("root", "monitors", "Monitor config root.")
	dryRun := flags.Bool("dry-run", false, "Print planned monitors without connecting.")
	includeTodo := flags.Bool("include-todo", false, "Import #TODO placeholder URLs.")
	output := flags.String("output", "outputs/monitors.json", "Payload path to write for reviewed import workflows.")
	flags.Parse(args)

	log.WithFields(log.Fields{
		"root":         *root,
		"dry_run":      *dryRun,
		"include_todo": *includeTodo,
		"output":       *output,
	}).Info("preparing monitor import payload")
	payloads := collectPayloads(*root, *includeTodo)
	if *dryRun {
		for _, payload := range payloads {
			fmt.Printf("%s | %s | %s | %s %s\n", payload.App, payload.Group, payload.Name, payload.Method, payload.URL)
		}
		log.WithField("monitor_count", len(payloads)).Info("dry run complete")
		fmt.Printf("Planned monitors: %d\n", len(payloads))
		return
	}

	if err := writePayload(*output, payloads); err != nil {
		log.WithError(err).WithField("output", *output).Error("failed to write monitor payload")
		fmt.Println(err)
		os.Exit(1)
	}
	log.WithFields(log.Fields{"monitor_count": len(payloads), "output": *output}).Info("monitor payload written")
	fmt.Printf("Wrote %d monitor payloads to %s\n", len(payloads), *output)
	fmt.Println("Review this payload before importing it into Uptime Kuma or wiring it into API automation.")
}

func runSync(args []string) {
	flags := flag.NewFlagSet("sync", flag.ExitOnError)
	root := flags.String("root", "monitors", "Monitor config root.")
	output := flags.String("output", "outputs/monitors.json", "Output JSON path.")
	includeTodo := flags.Bool("include-todo", false, "Include #TODO placeholder URLs.")
	flags.Parse(args)

	log.WithFields(log.Fields{
		"root":         *root,
		"include_todo": *includeTodo,
		"output":       *output,
	}).Info("syncing monitor payload")
	payloads := collectPayloads(*root, *includeTodo)
	if err := writePayload(*output, payloads); err != nil {
		log.WithError(err).WithField("output", *output).Error("failed to write monitor payload")
		fmt.Println(err)
		os.Exit(1)
	}
	log.WithFields(log.Fields{"monitor_count": len(payloads), "output": *output}).Info("monitor payload written")
	fmt.Printf("Wrote %d monitor payloads to %s\n", len(payloads), *output)
}

func collectPayloads(root string, includeTodo bool) []MonitorPayload {
	if err := ensureNoValidationErrors(root); err != nil {
		os.Exit(1)
	}

	files, err := loadMonitorFiles(root)
	if err != nil {
		log.WithError(err).WithField("root", root).Error("failed to load monitor files")
		fmt.Println(err)
		os.Exit(1)
	}

	payloads := []MonitorPayload{}
	for _, file := range files {
		for _, monitor := range file.Monitors {
			if !includeTodo && strings.HasPrefix(monitor.URL, "#TODO") {
				log.WithFields(log.Fields{
					"name":  monitor.Name,
					"group": file.Group,
				}).Debug("skipping TODO monitor")
				continue
			}
			payloads = append(payloads, toPayload(file.App, file.Group, monitor))
		}
	}
	log.WithFields(log.Fields{
		"monitor_count": len(payloads),
		"include_todo":  includeTodo,
	}).Info("monitor payloads collected")
	return payloads
}
