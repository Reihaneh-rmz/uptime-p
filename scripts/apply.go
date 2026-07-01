package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

const kumaRequestTimeout = 15 * time.Second
const telegramNotificationName = "Telegram (uptime-monitoring)"

type kumaAckResponse struct {
	OK        bool   `json:"ok"`
	Msg       string `json:"msg"`
	MonitorID int    `json:"monitorID"`
	ID        int    `json:"id"`
}

func runApply(args []string) {
	flags := flag.NewFlagSet("apply", flag.ExitOnError)
	root := flags.String("root", "monitors", "Monitor config root.")
	includeTodo := flags.Bool("include-todo", false, "Apply #TODO placeholder URLs.")
	flags.Parse(args)

	kumaURL := strings.TrimSpace(os.Getenv("UPTIME_KUMA_URL"))
	username := strings.TrimSpace(os.Getenv("UPTIME_KUMA_USER"))
	password := os.Getenv("UPTIME_KUMA_PASSWORD")
	if kumaURL == "" || username == "" || password == "" {
		log.Error("UPTIME_KUMA_URL, UPTIME_KUMA_USER, and UPTIME_KUMA_PASSWORD must be set to apply monitors")
		fmt.Println("UPTIME_KUMA_URL, UPTIME_KUMA_USER, and UPTIME_KUMA_PASSWORD must be set to apply monitors")
		os.Exit(1)
	}

	payloads := collectPayloads(*root, *includeTodo)

	log.WithField("url", kumaURL).Info("connecting to uptime kuma")
	client, err := connectKuma(kumaURL)
	if err != nil {
		log.WithError(err).Error("failed to connect to uptime kuma")
		fmt.Println(err)
		os.Exit(1)
	}
	defer client.close()

	existing := map[string]bool{}
	client.on("monitorList", func(eventArgs []json.RawMessage) {
		if len(eventArgs) == 0 {
			return
		}
		var list map[string]struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(eventArgs[0], &list); err != nil {
			return
		}
		for _, monitor := range list {
			existing[monitor.Name] = true
		}
	})

	existingNotifications := map[string]int{}
	client.on("notificationList", func(eventArgs []json.RawMessage) {
		if len(eventArgs) == 0 {
			return
		}
		var list []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(eventArgs[0], &list); err != nil {
			return
		}
		for _, notification := range list {
			existingNotifications[notification.Name] = notification.ID
		}
	})

	if err := ensureKumaAccount(client, username, password); err != nil {
		log.WithError(err).Error("failed to provision uptime kuma admin account")
		fmt.Println(err)
		os.Exit(1)
	}

	loginArgs, err := client.emitWithAck(kumaRequestTimeout, "login", map[string]string{
		"username": username,
		"password": password,
	})
	if err != nil {
		log.WithError(err).Error("uptime kuma login request failed")
		fmt.Println(err)
		os.Exit(1)
	}
	var loginResp kumaAckResponse
	if len(loginArgs) > 0 {
		_ = json.Unmarshal(loginArgs[0], &loginResp)
	}
	if !loginResp.OK {
		log.WithField("msg", loginResp.Msg).Error("uptime kuma login failed")
		fmt.Println("Uptime Kuma login failed: " + loginResp.Msg)
		os.Exit(1)
	}
	log.WithField("user", username).Info("authenticated with uptime kuma")

	time.Sleep(500 * time.Millisecond)
	log.WithField("existing_monitor_count", len(existing)).Info("fetched existing monitors")

	telegramNotificationID := 0
	telegramBotToken := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	telegramChatID := strings.TrimSpace(os.Getenv("TELEGRAM_CHAT_ID"))
	if telegramBotToken != "" && telegramChatID != "" {
		id, err := ensureTelegramNotification(client, existingNotifications, telegramBotToken, telegramChatID)
		if err != nil {
			log.WithError(err).Warn("failed to set up telegram notification, monitors will be created without it")
		} else {
			telegramNotificationID = id
		}
	} else {
		log.Debug("TELEGRAM_BOT_TOKEN/TELEGRAM_CHAT_ID not set, skipping telegram notification setup")
	}

	created, skipped, failed := 0, 0, 0
	for _, payload := range payloads {
		if existing[payload.Name] {
			log.WithField("name", payload.Name).Info("monitor already exists, skipping")
			skipped++
			continue
		}

		addArgs, err := client.emitWithAck(kumaRequestTimeout, "add", monitorAddRequest(payload, telegramNotificationID))
		if err != nil {
			log.WithError(err).WithField("name", payload.Name).Error("add monitor request failed")
			failed++
			continue
		}
		var addResp kumaAckResponse
		if len(addArgs) > 0 {
			_ = json.Unmarshal(addArgs[0], &addResp)
		}
		if !addResp.OK {
			log.WithFields(log.Fields{"name": payload.Name, "msg": addResp.Msg}).Error("failed to add monitor")
			failed++
			continue
		}

		existing[payload.Name] = true
		log.WithFields(log.Fields{"name": payload.Name, "monitor_id": addResp.MonitorID}).Info("monitor created")
		created++
	}

	log.WithFields(log.Fields{"created": created, "skipped": skipped, "failed": failed}).Info("apply complete")
	fmt.Printf("Apply complete: %d created, %d skipped, %d failed\n", created, skipped, failed)
	if failed > 0 {
		os.Exit(1)
	}
}

func ensureKumaAccount(client *kumaClient, username string, password string) error {
	setupArgs, err := client.emitWithAck(kumaRequestTimeout, "setup", username, password)
	if err != nil {
		return fmt.Errorf("setup request failed: %w", err)
	}
	var setupResp kumaAckResponse
	if len(setupArgs) > 0 {
		_ = json.Unmarshal(setupArgs[0], &setupResp)
	}
	if setupResp.OK {
		log.WithField("user", username).Info("created uptime kuma admin account")
		return nil
	}
	log.WithField("msg", setupResp.Msg).Debug("uptime kuma setup skipped, account likely already exists")
	return nil
}

func monitorAddRequest(payload MonitorPayload, notificationID int) map[string]interface{} {
	description := payload.Description
	context := fmt.Sprintf("app=%s group=%s", payload.App, payload.Group)
	if description != "" {
		description = description + " | " + context
	} else {
		description = context
	}

	notificationIDList := map[string]bool{}
	if notificationID != 0 {
		notificationIDList[strconv.Itoa(notificationID)] = true
	}

	return map[string]interface{}{
		"name":                 payload.Name,
		"description":          description,
		"type":                 payload.Type,
		"url":                  payload.URL,
		"method":               payload.Method,
		"accepted_statuscodes": payload.AcceptedStatusCodes,
		"interval":             payload.Interval,
		"retryInterval":        payload.RetryInterval,
		"maxretries":           payload.MaxRetries,
		"timeout":              payload.Timeout,
		"notificationIDList":   notificationIDList,
		"kafkaProducerBrokers": []string{},
		"kafkaProducerSaslOptions": map[string]interface{}{
			"mechanism": "None",
		},
	}
}

func ensureTelegramNotification(client *kumaClient, existing map[string]int, botToken string, chatID string) (int, error) {
	if id, ok := existing[telegramNotificationName]; ok {
		log.WithField("notification_id", id).Info("telegram notification already exists, reusing")
		return id, nil
	}

	payload := map[string]interface{}{
		"name":             telegramNotificationName,
		"type":             "telegram",
		"isDefault":        false,
		"applyExisting":    false,
		"telegramBotToken": botToken,
		"telegramChatID":   chatID,
	}

	respArgs, err := client.emitWithAck(kumaRequestTimeout, "addNotification", payload, nil)
	if err != nil {
		return 0, fmt.Errorf("addNotification request failed: %w", err)
	}
	var resp kumaAckResponse
	if len(respArgs) > 0 {
		_ = json.Unmarshal(respArgs[0], &resp)
	}
	if !resp.OK {
		return 0, fmt.Errorf("uptime kuma rejected telegram notification: %s", resp.Msg)
	}

	log.WithField("notification_id", resp.ID).Info("created telegram notification")
	return resp.ID, nil
}
