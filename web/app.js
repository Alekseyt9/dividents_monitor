const rows = document.querySelector("#holdingRows");
const rowTemplate = document.querySelector("#rowTemplate");
const form = document.querySelector("#portfolioForm");
const addRowButton = document.querySelector("#addRow");
const sideTotal = document.querySelector("#sideTotal");
const sideTotalLabel = document.querySelector("#sideTotalLabel");
const sideCount = document.querySelector("#sideCount");
const eventCount = document.querySelector("#eventCount");
const eventLabel = document.querySelector("#eventLabel");
const eventHint = document.querySelector("#eventHint");
const futureTotal = document.querySelector("#futureTotal");
const futureCount = document.querySelector("#futureCount");
const pastTotal = document.querySelector("#pastTotal");
const updatedAt = document.querySelector("#updatedAt");
const chart = document.querySelector("#chart");
const chartTitle = document.querySelector("#chartTitle");
const tableTitle = document.querySelector("#tableTitle");
const eventsBody = document.querySelector("#eventsBody");
const warnings = document.querySelector("#warnings");
const filterTags = document.querySelector("#filterTags");

const fallbackHoldings = [
  { ticker: "SBER", shares: 100 },
  { ticker: "GAZP", shares: 200 },
  { ticker: "LKOH", shares: 10 },
];

const filters = {
  paidYear: {
    label: "Выплачено в этом году",
    totalLabel: "Выплачено в этом году",
    empty: "Выплаченные дивиденды за этот год по выбранным тикерам не найдены.",
    match: (event, ctx) => !event.isFuture && getYear(event.recordDate) === ctx.currentYear,
  },
  yearAll: {
    label: "Выплачено + будет в этом году",
    totalLabel: "Итого за этот год",
    empty: "Выплаты за этот год по выбранным тикерам не найдены.",
    match: (event, ctx) => getYear(event.recordDate) === ctx.currentYear,
  },
  nextYear: {
    label: "Будет в следующем году",
    totalLabel: "Будет в следующем году",
    empty: "Будущие выплаты на следующий год по выбранным тикерам не найдены.",
    match: (event, ctx) => event.isFuture && getYear(event.recordDate) === ctx.nextYear,
  },
  allFuture: {
    label: "Все будущие выплаты",
    totalLabel: "Все будущие выплаты",
    empty: "Будущие выплаты по выбранным тикерам не найдены.",
    match: (event) => event.isFuture,
  },
};

const money = new Intl.NumberFormat("ru-RU", {
  style: "currency",
  currency: "RUB",
  maximumFractionDigits: 2,
});

let currentData = null;
let activeFilter = "yearAll";

function addRow(ticker = "", shares = "") {
  const node = rowTemplate.content.firstElementChild.cloneNode(true);
  node.querySelector("[name=ticker]").value = ticker;
  node.querySelector("[name=shares]").value = shares;
  node.querySelector(".remove-row").addEventListener("click", () => {
    if (rows.children.length > 1) node.remove();
  });
  rows.appendChild(node);
}

function collectHoldings() {
  return [...rows.querySelectorAll(".holding-row")]
    .map((row) => ({
      ticker: row.querySelector("[name=ticker]").value.trim().toUpperCase(),
      shares: Number(row.querySelector("[name=shares]").value.replace(",", ".")),
    }))
    .filter((item) => item.ticker || item.shares);
}

async function calculate(event) {
  event.preventDefault();
  setLoading(true);
  clearWarnings();

  try {
    const response = await fetch("/api/dividends", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ holdings: collectHoldings() }),
    });

    const data = await response.json();
    if (!response.ok) throw new Error(data.error || "Ошибка расчета");
    render(data);
  } catch (error) {
    showWarnings([error.message]);
  } finally {
    setLoading(false);
  }
}

function render(data) {
  currentData = data;
  updatedAt.textContent = `Обновлено: ${data.updatedAt}`;
  pastTotal.textContent = data.holdingCount || 0;
  showWarnings(data.warnings || []);
  applyFilter(activeFilter);
}

function applyFilter(filterName) {
  activeFilter = filterName;
  updateFilterTags();

  const data = currentData || { events: [], holdingCount: 0 };
  const filter = filters[activeFilter];
  const ctx = currentContext();
  const events = (data.events || []).filter((item) => filter.match(item, ctx));
  const total = roundMoney(events.reduce((sum, item) => sum + item.amount, 0));
  const futureEvents = events.filter((item) => item.isFuture).length;
  const pastEvents = events.length - futureEvents;

  sideTotalLabel.textContent = filter.totalLabel;
  sideTotal.textContent = money.format(total);
  sideCount.textContent = `${events.length} выплат, позиций: ${data.holdingCount || 0}`;
  eventLabel.textContent = filter.label;
  eventCount.textContent = events.length;
  eventHint.textContent = `${pastEvents} выплачено, ${futureEvents} впереди`;
  futureTotal.textContent = money.format(total);
  futureCount.textContent = `${events.length} событий в выбранном срезе`;
  chartTitle.textContent = `График: ${filter.label.toLowerCase()}`;
  tableTitle.textContent = filter.label;

  renderChart(buildMonthlyChart(events), filter.empty);
  renderTable(events);
}

function updateFilterTags() {
  filterTags.querySelectorAll(".filter-chip").forEach((button) => {
    const active = button.dataset.filter === activeFilter;
    button.classList.toggle("active", active);
    button.setAttribute("aria-pressed", String(active));
  });
}

function currentContext() {
  const currentYear = new Date().getFullYear();
  return { currentYear, nextYear: currentYear + 1 };
}

function buildMonthlyChart(events) {
  const buckets = new Map();
  for (const event of events) {
    const key = event.recordDate.slice(0, 7);
    const current = buckets.get(key) || { amount: 0, count: 0 };
    current.amount += event.amount;
    current.count += 1;
    buckets.set(key, current);
  }

  return [...buckets.entries()]
    .sort(([left], [right]) => left.localeCompare(right))
    .map(([key, value]) => ({
      month: formatMonth(key),
      amount: roundMoney(value.amount),
      count: value.count,
    }));
}

function renderChart(points, emptyText) {
  if (!points.length) {
    chart.className = "chart empty-state";
    chart.textContent = emptyText;
    return;
  }

  chart.className = "chart";
  const width = Math.max(980, points.length * 58 + 120);
  const height = 350;
  const pad = { top: 24, right: 24, bottom: 58, left: 86 };
  const innerW = width - pad.left - pad.right;
  const innerH = height - pad.top - pad.bottom;
  const max = Math.max(...points.map((p) => p.amount), 1);
  const niceMax = Math.ceil(max / 10000) * 10000 || max;
  const gap = 14;
  const barW = Math.max(22, (innerW - gap * (points.length - 1)) / points.length);
  const ticks = [0, 0.25, 0.5, 0.75, 1];

  const grid = ticks.map((t) => {
    const y = pad.top + innerH - innerH * t;
    return `<g><line x1="${pad.left}" y1="${y}" x2="${width - pad.right}" y2="${y}" stroke="#e5eaf2"/><text x="${pad.left - 12}" y="${y + 5}" text-anchor="end" fill="#66738a" font-size="12">${formatShort(niceMax * t)}</text></g>`;
  }).join("");

  const bars = points.map((point, index) => {
    const x = pad.left + index * (barW + gap);
    const barH = Math.max(2, (point.amount / niceMax) * innerH);
    const y = pad.top + innerH - barH;
    return `<g>
      <rect x="${x}" y="${y}" width="${barW}" height="${barH}" rx="5" fill="#079455"/>
      <text x="${x + barW / 2}" y="${y - 8}" text-anchor="middle" fill="#11213d" font-size="12" font-weight="700">${formatShort(point.amount)}</text>
      <text x="${x + barW / 2}" y="${height - 24}" text-anchor="middle" fill="#506079" font-size="12">${point.month}</text>
    </g>`;
  }).join("");

  chart.innerHTML = `<svg viewBox="0 0 ${width} ${height}" role="img" aria-label="График дивидендов по месяцам">
    <rect width="${width}" height="${height}" fill="transparent"/>
    ${grid}
    ${bars}
  </svg>`;
}

function renderTable(events) {
  if (!events.length) {
    eventsBody.innerHTML = `<tr><td colspan="7" class="empty-cell">Нет данных для отображения</td></tr>`;
    return;
  }

  eventsBody.innerHTML = events.map((event) => `
    <tr>
      <td>${formatDate(event.recordDate)}</td>
      <td><strong>${escapeHtml(event.ticker)}</strong></td>
      <td>${escapeHtml(event.company)}</td>
      <td>${formatNumber(event.shares)}</td>
      <td>${formatNumber(event.value)} ${escapeHtml(event.currency)}</td>
      <td><strong>${money.format(event.amount)}</strong></td>
      <td><span class="status ${event.isFuture ? "future" : "past"}">${escapeHtml(event.status)}</span></td>
    </tr>
  `).join("");
}

function setLoading(isLoading) {
  form.querySelector(".primary-button").disabled = isLoading;
  form.querySelector(".primary-button").textContent = isLoading ? "Считаю..." : "Посчитать";
}

function showWarnings(items) {
  if (!items.length) {
    warnings.hidden = true;
    warnings.textContent = "";
    return;
  }
  warnings.hidden = false;
  warnings.innerHTML = items.map((item) => `<div>${escapeHtml(item)}</div>`).join("");
}

function clearWarnings() {
  showWarnings([]);
}

function formatShort(value) {
  if (value >= 1000000) return `${formatNumber(value / 1000000)} млн ₽`;
  if (value >= 1000) return `${formatNumber(value / 1000)} тыс ₽`;
  return `${formatNumber(value)} ₽`;
}

function formatNumber(value) {
  return new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 }).format(value);
}

function formatDate(value) {
  const [year, month, day] = value.split("-");
  return `${day}.${month}.${year}`;
}

function formatMonth(value) {
  const months = ["янв", "фев", "мар", "апр", "май", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"];
  const [year, month] = value.split("-");
  return `${months[Number(month) - 1]} ${year}`;
}

function getYear(value) {
  return Number(value.slice(0, 4));
}

function roundMoney(value) {
  return Math.round(value * 100) / 100;
}

function escapeHtml(value) {
  return String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#039;");
}

addRowButton.addEventListener("click", () => addRow());
form.addEventListener("submit", calculate);
filterTags.addEventListener("click", (event) => {
  const button = event.target.closest(".filter-chip");
  if (!button) return;
  applyFilter(button.dataset.filter);
});
loadConfig();

async function loadConfig() {
  try {
    const response = await fetch("/api/config");
    const data = await response.json();
    const holdings = Array.isArray(data.holdings) && data.holdings.length ? data.holdings : fallbackHoldings;
    rows.innerHTML = "";
    holdings.forEach((item) => addRow(item.ticker, item.shares));
  } catch (error) {
    fallbackHoldings.forEach((item) => addRow(item.ticker, item.shares));
    showWarnings(["Не удалось прочитать portfolio.json, загружен пример портфеля"]);
  }
  form.requestSubmit();
}
