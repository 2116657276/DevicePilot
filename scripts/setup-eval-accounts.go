//go:build ignore

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type noopAgent struct{}

func (noopAgent) Run(context.Context, application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{}, domain.ErrDependency
}

type evalAccount struct {
	Email    string `json:"email"`
	Token    string `json:"token"`
	DeviceID string `json:"deviceId"`
}

func main() {
	var (
		dbURL = flag.String("db", os.Getenv("DATABASE_URL"), "PostgreSQL URL")
		count = flag.Int("count", 50, "Number of accounts to provision")
	)
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	store, err := postgres.New(ctx, *dbURL, 8, 2)
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect db: %v\n", err)
		os.Exit(1)
	}
	defer store.Close()

	app, err := application.NewService(application.ServiceOptions{
		Store:      store,
		Clock:      platform.RealClock{},
		IDs:        platform.RandomIDs{},
		Tokens:     application.RandomTokenIssuer{},
		Passwords:  application.BcryptPasswordHasher{},
		Agent:      noopAgent{},
		SessionTTL: 24 * time.Hour,
		DraftTTL:   15 * time.Minute,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "init service: %v\n", err)
		os.Exit(1)
	}

	const password = "EvalPerfPassword123!"
	accounts := make([]evalAccount, 0, *count)
	for i := 1; i <= *count; i++ {
		email := fmt.Sprintf("eval-perf-%02d@example.test", i)
		_, regErr := app.Register(ctx, application.RegisterCommand{
			Email:       email,
			Password:    password,
			DisplayName: fmt.Sprintf("Eval Perf User %02d", i),
		})
		if regErr != nil && !errors.Is(regErr, domain.ErrConflict) {
			fmt.Fprintf(os.Stderr, "register %s: %v\n", email, regErr)
			os.Exit(1)
		}

		loginRes, err := app.Login(ctx, application.LoginCommand{
			Email:    email,
			Password: password,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "login %s: %v\n", email, err)
			os.Exit(1)
		}

		page, err := app.ListDevicesPage(ctx, loginRes.User, application.DeviceListQuery{Limit: 10})
		if err != nil {
			fmt.Fprintf(os.Stderr, "list devices %s: %v\n", email, err)
			os.Exit(1)
		}
		var deviceID string
		for _, d := range page.Items {
			if d.Brand == "Voron" && d.Model == "V2.4" {
				deviceID = d.ID.String()
				break
			}
		}
		if deviceID == "" {
			dev, err := app.CreateDevice(ctx, application.CreateDeviceCommand{
				Actor:        loginRes.User,
				Brand:        "Voron",
				Model:        "V2.4",
				SerialNumber: fmt.Sprintf("VORON-EVAL-%04d", i),
				PurchaseDate: "2026-01-15",
				Notes:        "Experiment 1B steady-state control plane benchmark device",
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "create device %s: %v\n", email, err)
				os.Exit(1)
			}
			deviceID = dev.ID.String()
		}

		accounts = append(accounts, evalAccount{
			Email:    email,
			Token:    loginRes.SessionToken,
			DeviceID: deviceID,
		})
	}

	if err := json.NewEncoder(os.Stdout).Encode(accounts); err != nil {
		fmt.Fprintf(os.Stderr, "encode accounts: %v\n", err)
		os.Exit(1)
	}
}
