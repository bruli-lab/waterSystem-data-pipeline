package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/bruli-lab/waterSystem-data-pipeline/internal/config"
	executedlogs "github.com/bruli-lab/waterSystem-data-pipeline/internal/domain/executed_logs"
	"github.com/bruli-lab/waterSystem-data-pipeline/internal/domain/forecast"
	"github.com/bruli-lab/waterSystem-data-pipeline/internal/domain/terrace_weather"
	apiinfra "github.com/bruli-lab/waterSystem-data-pipeline/internal/infra/api"
	httpinfra "github.com/bruli-lab/waterSystem-data-pipeline/internal/infra/http"
	"github.com/bruli-lab/waterSystem-data-pipeline/internal/infra/influxdb2"
	"github.com/bruli-lab/waterSystem-data-pipeline/internal/infra/nats"
	"github.com/bruli-lab/waterSystem-data-pipeline/internal/infra/tracing"
	"github.com/robfig/cron/v3"
	"go.opentelemetry.io/otel"
)

const serviceName = "waterSystem-data-pipeline"

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()
	conf, err := config.New()
	if err != nil {
		fmt.Printf("Error loading config: %v\n", err)
		return err
	}
	log := buildLog(conf.LogLevel)

	tracingProv, err := tracing.InitTracing(ctx, serviceName)
	if err != nil {
		log.ErrorContext(ctx, "Error initializing tracing", "err", err)
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err = tracingProv.Shutdown(shutdownCtx); err != nil {
			log.ErrorContext(ctx, "Error shutting down tracing", "err", err)
		}
	}()

	tracer := otel.Tracer(serviceName)

	serverListener, err := net.Listen("tcp", conf.ServerHost)
	log.InfoContext(ctx, "Starting server", "host", conf.ServerHost)
	if err != nil {
		log.ErrorContext(ctx, "Error starting server", "err", err)
		return err
	}
	defer func() {
		_ = serverListener.Close()
	}()

	forecastPred := buildForecastPrediction(conf, log)

	cronJob, err := buildCron()
	if err != nil {
		log.ErrorContext(ctx, "Error creating cron", "err", err)
		return err
	}
	forecastCh := make(chan struct{})
	defer close(forecastCh)

	errCh := make(chan error)
	defer close(errCh)

	go recurrentForecast(ctx, forecastCh, forecastPred, log)
	go func() {
		if err := forecastCron(ctx, cronJob, forecastPred, log, forecastCh); err != nil {
			errCh <- err
		}
	}()

	consumer, err := nats.NewConsumer(ctx, conf.NatsServerURL, nats.Subjects)
	if err != nil {
		slog.ErrorContext(ctx, "Error starting consumer", "err", err.Error())
		return err
	}
	executionLogsConsumer, err := consumer.Create(ctx, nats.ExecutionLogsSubject)
	if err != nil {
		slog.ErrorContext(ctx, "Error starting execution logs consumer", "err", err.Error())
		return err
	}
	execLogRepo := influxdb2.NewExecutedLogsRepository(conf.InfluxDBURL, conf.InfluxDBToken, conf.InfluxDBOrg, conf.InfluxDBBucket, tracer)
	defer execLogRepo.Close()
	elCreate := executedlogs.NewCreate(execLogRepo)
	executionLogHandler := nats.NewExecutionLogsHandler(log, elCreate, tracer)

	terraceWeatherConsumer, err := consumer.Create(ctx, nats.TerraceWeatherSubject)
	if err != nil {
		slog.ErrorContext(ctx, "Error starting terrace weather consumer", "err", err.Error())
		return err
	}
	twRepo := influxdb2.NewTerraceWeatherRepository(conf.InfluxDBURL, conf.InfluxDBToken, conf.InfluxDBOrg, conf.InfluxDBBucket, tracer)
	defer twRepo.Close()
	twCreate := terrace_weather.NewCreate(twRepo)
	terraceWeatherHandler := nats.NewTerraceWeatherHandler(log, twCreate, tracer)

	go nats.Consume(ctx, executionLogsConsumer, log, executionLogHandler.Handle)
	go nats.Consume(ctx, terraceWeatherConsumer, log, terraceWeatherHandler.Handle)

	srv := httpinfra.NewServer(conf.ServerHost, forecastPred, log)
	defer func() {
		log.InfoContext(ctx, "Closing server")
		_ = srv.Shutdown(ctx)
	}()

	go func() {
		if err := runHTTPServer(ctx, srv, log, serverListener); err != nil {
			errCh <- err
		}
	}()

	if err := <-errCh; err != nil {
		return err
	}
	return nil
}

func recurrentForecast(ctx context.Context, ch <-chan struct{}, pred *forecast.Prediction, log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			log.InfoContext(ctx, "Recurrent forecast stopped")
			return

		case _, ok := <-ch:
			if !ok {
				log.InfoContext(ctx, "Recurrent forecast channel closed")
				return
			}
			log.InfoContext(ctx, "Recurrent forecast started...")
			ticker := time.NewTicker(30 * time.Minute)

			for {
				select {
				case <-ctx.Done():
					log.InfoContext(ctx, "Recurrent forecast context done")
					ticker.Stop()
					return

				case <-ticker.C:
					err := pred.Get(ctx, forecast.Tomorrow())
					if err != nil {
						log.ErrorContext(ctx, "Error getting forecast on recurrent process", "err", err)
						continue
					}

					log.InfoContext(ctx, "Recurrent forecast prediction finished")
					ticker.Stop()
				}
			}
		}
	}
}

func forecastCron(ctx context.Context, c *cron.Cron, pred *forecast.Prediction, log *slog.Logger, ch chan<- struct{}) error {
	defer c.Stop()
	_, err := c.AddFunc("30 8 * * *", func() {
		if err := pred.Get(ctx, forecast.Tomorrow()); err != nil {
			log.ErrorContext(ctx, "Error getting forecast", "err", err)
			ch <- struct{}{}
		}
		log.InfoContext(ctx, "Forecast prediction finished")
	})
	if err != nil {
		log.ErrorContext(ctx, "Error adding cron job", "err", err)
		return err
	}
	log.InfoContext(ctx, "Forecast cron prediction started")
	c.Start()
	<-ctx.Done()
	log.InfoContext(ctx, "Forecast cron prediction stopped")
	return nil
}

func buildForecastPrediction(conf *config.Config, log *slog.Logger) *forecast.Prediction {
	foreCastWeathRepo := influxdb2.NewForecastWeatherRepository(conf.InfluxDBURL, conf.InfluxDBToken, conf.InfluxDBOrg, conf.InfluxDBBucket)
	opMetReader := apiinfra.NewOpenMeteoReader(apiinfra.OpenMeteoAPI, conf.OpenMeteoLatitude, conf.OpenMeteoLongitude)
	return forecast.NewPrediction(opMetReader, foreCastWeathRepo, log)
}

func buildLog(level string) *slog.Logger {
	levels := map[string]slog.Level{
		"info":  slog.LevelInfo,
		"debug": slog.LevelDebug,
		"error": slog.LevelError,
		"warn":  slog.LevelWarn,
	}
	l := levels[level]

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: l,
	})

	log := slog.New(handler)
	log.With("service", serviceName)
	return log
}

func runHTTPServer(ctx context.Context, srv *http.Server, log *slog.Logger, serverListener net.Listener) error {
	go shutdown(ctx, srv, log)

	if err := srv.Serve(serverListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.ErrorContext(ctx, "Error starting server", "err", err)
		return err
	}
	return nil
}

func shutdown(ctx context.Context, srv *http.Server, log *slog.Logger) {
	<-ctx.Done()
	log.InfoContext(ctx, "Ctrl+C received, shutting down server")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("error shutting down server", "err", err)
	}
}

func buildCron() (*cron.Cron, error) {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		return nil, err
	}
	c := cron.New(cron.WithLocation(loc))
	return c, nil
}
