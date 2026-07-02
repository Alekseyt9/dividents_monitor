package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web/*
var webFS embed.FS

type holdingRequest struct {
	Ticker string  `json:"ticker"`
	Shares float64 `json:"shares"`
}

type calculateRequest struct {
	Holdings []holdingRequest `json:"holdings"`
}

type configResponse struct {
	Holdings []holdingRequest `json:"holdings"`
}

type dividendEvent struct {
	Ticker       string  `json:"ticker"`
	Company      string  `json:"company"`
	RecordDate   string  `json:"recordDate"`
	Value        float64 `json:"value"`
	Currency     string  `json:"currency"`
	Shares       float64 `json:"shares"`
	Amount       float64 `json:"amount"`
	Status       string  `json:"status"`
	DaysFromNow  int     `json:"daysFromNow"`
	IsFuture     bool    `json:"isFuture"`
	DisplayMonth string  `json:"displayMonth"`
}

type monthPoint struct {
	Month  string  `json:"month"`
	Amount float64 `json:"amount"`
	Count  int     `json:"count"`
}

type calculateResponse struct {
	UpdatedAt    string          `json:"updatedAt"`
	HoldingCount int             `json:"holdingCount"`
	Total        float64         `json:"total"`
	FutureTotal  float64         `json:"futureTotal"`
	PastTotal    float64         `json:"pastTotal"`
	EventCount   int             `json:"eventCount"`
	FutureCount  int             `json:"futureCount"`
	Events       []dividendEvent `json:"events"`
	MonthlyChart []monthPoint    `json:"monthlyChart"`
	Warnings     []string        `json:"warnings"`
}

type snowballCalendarResponse struct {
	Data       []snowballDividend `json:"data"`
	TotalCount int                `json:"totalCount"`
}

type snowballDividend struct {
	Ticker             string  `json:"ticker"`
	Name               string  `json:"name"`
	PerShare           float64 `json:"perShare"`
	PerShareInCurrency float64 `json:"perShareInCurrency"`
	ItemDate           string  `json:"itemDate"`
	PaymentDate        string  `json:"paymentDate"`
	LastPurchaseDate   string  `json:"lastPurchaseDate"`
	Status             string  `json:"status"`
	PaymentType        string  `json:"paymentType"`
	Currency           string  `json:"currency"`
	DivCurrency        string  `json:"divCurrency"`
	IsRecommended      bool    `json:"isRecommended"`
}

type moexDividends struct {
	Dividends struct {
		Columns []string        `json:"columns"`
		Data    [][]interface{} `json:"data"`
	} `json:"dividends"`
}

var snowballCache = struct {
	sync.Mutex
	expires time.Time
	items   []snowballDividend
}{}

var companyNames = map[string]string{
	"SBER":  "Сбербанк",
	"SBERP": "Сбербанк-п",
	"GAZP":  "Газпром",
	"LKOH":  "ЛУКОЙЛ",
	"ROSN":  "Роснефть",
	"NVTK":  "НОВАТЭК",
	"TATN":  "Татнефть",
	"TATNP": "Татнефть-п",
	"GMKN":  "Норникель",
	"MGNT":  "Магнит",
	"MTSS":  "МТС",
	"MOEX":  "Мосбиржа",
	"PHOR":  "ФосАгро",
	"CHMF":  "Северсталь",
	"NLMK":  "НЛМК",
	"PLZL":  "Полюс",
	"ALRS":  "АЛРОСА",
	"TRNFP": "Транснефть-п",
	"IRAO":  "Интер РАО",
	"FEES":  "Россети",
	"VTBR":  "ВТБ",
	"AFLT":  "Аэрофлот",
	"YDEX":  "Яндекс",
	"X5":    "КЦ ИКС 5",
	"MAGN":  "ММК",
	"NMTP":  "НМТП",
	"RASP":  "Распадская",
	"RTKMP": "Ростелеком-п",
	"AGRO":  "Русагро",
	"FLOT":  "Совкомфлот",
	"SNGS":  "Сургутнефтегаз",
	"SNGSP": "Сургутнефтегаз-п",
	"T":     "Т-Технологии",
	"AFKS":  "АФК Система",
	"FESH":  "ДВМП",
	"MTLR":  "Мечел",
	"MTLRP": "Мечел-п",
	"NKNCP": "Нижнекамскнефтехим-п",
	"POSI":  "Позитив",
	"RTKM":  "Ростелеком",
	"RUAL":  "Русал",
	"HYDR":  "Русгидро",
	"SGZH":  "Сегежа",
}

func main() {
	addr := flag.String("addr", ":8095", "HTTP listen address")
	configPath := flag.String("config", "portfolio.json", "portfolio config JSON path")
	flag.Parse()

	configHoldings, err := loadConfigHoldings(*configPath)
	if err != nil {
		log.Printf("config warning: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", indexHandler)
	mux.HandleFunc("/api/config", configHandler(configHoldings))
	mux.HandleFunc("/api/dividends", dividendsHandler)
	staticFS, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))

	log.Printf("divs_mon listening on http://localhost%s", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

func configHandler(holdings []holdingRequest) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, configResponse{Holdings: holdings})
	}
}

func loadConfigHoldings(path string) ([]holdingRequest, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s not found; starting with an empty portfolio", path)
		}
		return nil, err
	}
	defer file.Close()

	var cfg configResponse
	if err := json.NewDecoder(file).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	holdings, warnings := normalizeHoldings(cfg.Holdings)
	for _, warning := range warnings {
		log.Printf("config warning: %s", warning)
	}
	return holdings, nil
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	tpl, err := template.ParseFS(webFS, "web/index.html")
	if err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = tpl.Execute(w, nil)
}

func dividendsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req calculateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Некорректный JSON")
		return
	}

	holdings, warnings := normalizeHoldings(req.Holdings)
	if len(holdings) == 0 {
		writeJSONError(w, http.StatusBadRequest, "Добавьте хотя бы один тикер и количество акций")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	response := calculateResponse{
		UpdatedAt:    time.Now().Format("02.01.2006 15:04"),
		HoldingCount: len(holdings),
		Warnings:     warnings,
	}
	today := dateOnly(time.Now())

	events, err := buildSnowballDividendEvents(ctx, holdings, today)
	if err != nil {
		response.Warnings = append(response.Warnings, err.Error())
	} else {
		response.Events = append(response.Events, events...)
	}

	sort.Slice(response.Events, func(i, j int) bool {
		return response.Events[i].RecordDate < response.Events[j].RecordDate
	})

	for _, event := range response.Events {
		response.Total += event.Amount
		response.EventCount++
		if event.IsFuture {
			response.FutureTotal += event.Amount
			response.FutureCount++
		} else {
			response.PastTotal += event.Amount
		}
	}
	response.Total = roundMoney(response.Total)
	response.FutureTotal = roundMoney(response.FutureTotal)
	response.PastTotal = roundMoney(response.PastTotal)
	response.MonthlyChart = buildMonthlyChart(response.Events)
	if response.EventCount == 0 {
		response.Warnings = append(response.Warnings, "Планируемые будущие выплаты в Snowball для выбранных тикеров не найдены")
	}

	writeJSON(w, http.StatusOK, response)
}

func normalizeHoldings(input []holdingRequest) ([]holdingRequest, []string) {
	var holdings []holdingRequest
	var warnings []string
	seen := make(map[string]int)

	for _, item := range input {
		ticker := strings.ToUpper(strings.TrimSpace(item.Ticker))
		if ticker == "" {
			continue
		}
		if item.Shares <= 0 {
			warnings = append(warnings, fmt.Sprintf("%s: количество акций должно быть больше 0", ticker))
			continue
		}
		if idx, ok := seen[ticker]; ok {
			holdings[idx].Shares += item.Shares
			continue
		}
		seen[ticker] = len(holdings)
		holdings = append(holdings, holdingRequest{Ticker: ticker, Shares: item.Shares})
	}

	return holdings, warnings
}

func buildSnowballDividendEvents(ctx context.Context, holdings []holdingRequest, today time.Time) ([]dividendEvent, error) {
	calendar, err := fetchSnowballCalendar(ctx)
	if err != nil {
		return nil, err
	}

	byTicker := make(map[string]holdingRequest, len(holdings))
	for _, holding := range holdings {
		byTicker[holding.Ticker] = holding
	}

	yearStart := time.Date(today.Year(), time.January, 1, 0, 0, 0, 0, today.Location())
	var events []dividendEvent
	for _, item := range calendar {
		ticker := strings.ToUpper(strings.TrimSpace(item.Ticker))
		holding, ok := byTicker[ticker]
		if !ok || item.PaymentType != "div" {
			continue
		}

		date, err := parseSnowballDate(firstNonEmpty(item.PaymentDate, item.ItemDate, item.LastPurchaseDate))
		if err != nil || dateOnly(date).Before(yearStart) {
			continue
		}

		value := item.PerShareInCurrency
		if value <= 0 {
			value = item.PerShare
		}
		if value <= 0 {
			continue
		}

		currency := firstNonEmpty(item.DivCurrency, item.Currency, "RUB")
		company := strings.TrimSpace(item.Name)
		if company == "" {
			company = displayCompany(ticker)
		}
		paymentDate := dateOnly(date)
		isFuture := !paymentDate.Before(today)
		days := int(paymentDate.Sub(today).Hours() / 24)
		status := snowballStatus(item)
		if !isFuture {
			status = "выплачено"
		}

		events = append(events, dividendEvent{
			Ticker:       ticker,
			Company:      company,
			RecordDate:   date.Format("2006-01-02"),
			Value:        value,
			Currency:     currency,
			Shares:       holding.Shares,
			Amount:       roundMoney(value * holding.Shares),
			Status:       status,
			DaysFromNow:  days,
			IsFuture:     isFuture,
			DisplayMonth: russianMonth(date),
		})
	}

	return events, nil
}

func fetchSnowballCalendar(ctx context.Context) ([]snowballDividend, error) {
	now := time.Now()
	snowballCache.Lock()
	if now.Before(snowballCache.expires) && snowballCache.items != nil {
		items := append([]snowballDividend(nil), snowballCache.items...)
		snowballCache.Unlock()
		return items, nil
	}
	snowballCache.Unlock()

	const pageSize = 200
	var all []snowballDividend
	for page := 1; ; page++ {
		endpoint, err := url.Parse("https://snowball-income.com/extapi/api/public/dividend-calendar/paged")
		if err != nil {
			return nil, err
		}
		query := endpoint.Query()
		query.Set("type", "mcx")
		query.Set("dateType", "payment")
		query.Set("pageSize", fmt.Sprint(pageSize))
		query.Set("page", fmt.Sprint(page))
		query.Set("sortBy", "paymentDate")
		query.Set("sortDirection", "asc")
		endpoint.RawQuery = query.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Language", "ru")
		req.Header.Set("User-Agent", "divs_mon/1.0")
		req.Header.Set("X-Instance", "ru")
		req.Header.Set("X-User-Locale", "ru-RU")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, errors.New("не удалось получить календарь Snowball")
		}

		var payload snowballCalendarResponse
		decodeErr := json.NewDecoder(resp.Body).Decode(&payload)
		closeErr := resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("Snowball вернул HTTP %d", resp.StatusCode)
		}
		if decodeErr != nil {
			return nil, errors.New("не удалось прочитать ответ Snowball")
		}
		if closeErr != nil {
			return nil, closeErr
		}

		all = append(all, payload.Data...)
		if len(payload.Data) == 0 || payload.TotalCount == 0 || page*pageSize >= payload.TotalCount {
			break
		}
	}

	snowballCache.Lock()
	snowballCache.items = append([]snowballDividend(nil), all...)
	snowballCache.expires = now.Add(10 * time.Minute)
	snowballCache.Unlock()

	return all, nil
}

func parseSnowballDate(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	for _, layout := range []string{"2006-01-02T15:04:05", time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unknown date format %q", value)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func snowballStatus(item snowballDividend) string {
	switch item.Status {
	case "declared":
		return "объявлено"
	case "calculated":
		if item.IsRecommended {
			return "рекомендовано"
		}
		return "прогноз"
	default:
		return "планируется"
	}
}

func fetchTickerDividends(ctx context.Context, ticker string, shares float64, today time.Time) ([]dividendEvent, error) {
	url := fmt.Sprintf("https://iss.moex.com/iss/securities/%s/dividends.json?iss.meta=off", ticker)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "divs_mon/1.0")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.New("не удалось получить данные MOEX")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("MOEX вернула HTTP %d", resp.StatusCode)
	}

	var payload moexDividends
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, errors.New("не удалось прочитать ответ MOEX")
	}

	index := columnIndex(payload.Dividends.Columns)
	required := []string{"registryclosedate", "value", "currencyid"}
	for _, col := range required {
		if _, ok := index[col]; !ok {
			return nil, fmt.Errorf("в ответе MOEX нет колонки %s", col)
		}
	}

	var events []dividendEvent
	for _, row := range payload.Dividends.Data {
		recordDate, ok := valueString(row, index["registryclosedate"])
		if !ok || recordDate == "" {
			continue
		}
		date, err := time.Parse("2006-01-02", recordDate)
		if err != nil {
			continue
		}
		if dateOnly(date).Before(today) {
			continue
		}
		value, ok := valueFloat(row, index["value"])
		if !ok || value <= 0 {
			continue
		}
		currency, _ := valueString(row, index["currencyid"])
		if currency == "" {
			currency = "RUB"
		}

		days := int(dateOnly(date).Sub(today).Hours() / 24)

		events = append(events, dividendEvent{
			Ticker:       ticker,
			Company:      displayCompany(ticker),
			RecordDate:   recordDate,
			Value:        value,
			Currency:     currency,
			Shares:       shares,
			Amount:       roundMoney(value * shares),
			Status:       "планируется",
			DaysFromNow:  days,
			IsFuture:     true,
			DisplayMonth: russianMonth(date),
		})
	}

	if len(events) == 0 {
		return nil, nil
	}

	return events, nil
}

func columnIndex(columns []string) map[string]int {
	result := make(map[string]int, len(columns))
	for idx, name := range columns {
		result[strings.ToLower(name)] = idx
	}
	return result
}

func valueString(row []interface{}, idx int) (string, bool) {
	if idx < 0 || idx >= len(row) || row[idx] == nil {
		return "", false
	}
	switch v := row[idx].(type) {
	case string:
		return v, true
	default:
		return fmt.Sprint(v), true
	}
}

func valueFloat(row []interface{}, idx int) (float64, bool) {
	if idx < 0 || idx >= len(row) || row[idx] == nil {
		return 0, false
	}
	switch v := row[idx].(type) {
	case float64:
		return v, true
	case string:
		n, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func displayCompany(ticker string) string {
	if name, ok := companyNames[ticker]; ok {
		return name
	}
	return ticker
}

func buildMonthlyChart(events []dividendEvent) []monthPoint {
	type bucket struct {
		amount float64
		count  int
	}
	buckets := make(map[string]bucket)

	for _, event := range events {
		date, err := time.Parse("2006-01-02", event.RecordDate)
		if err != nil {
			continue
		}
		key := date.Format("2006-01")
		item := buckets[key]
		item.amount += event.Amount
		item.count++
		buckets[key] = item
	}

	keys := make([]string, 0, len(buckets))
	for key := range buckets {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	points := make([]monthPoint, 0, len(keys))
	for _, key := range keys {
		date, _ := time.Parse("2006-01", key)
		item := buckets[key]
		points = append(points, monthPoint{
			Month:  russianMonth(date),
			Amount: roundMoney(item.amount),
			Count:  item.count,
		})
	}
	return points
}

func russianMonth(date time.Time) string {
	months := []string{"янв", "фев", "мар", "апр", "май", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"}
	return fmt.Sprintf("%s %d", months[int(date.Month())-1], date.Year())
}

func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func roundMoney(value float64) float64 {
	return math.Round(value*100) / 100
}

func writeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
