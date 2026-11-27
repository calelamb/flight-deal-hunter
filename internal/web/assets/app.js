"use strict";

let allDeals = [];

const $ = (id) => document.getElementById(id);
const money = (v) => "$" + Math.round(v).toLocaleString("en-US");

function prettyDate(iso) {
  if (!iso) return "—";
  const d = new Date(iso + "T12:00:00");
  if (isNaN(d)) return iso;
  return d.toLocaleDateString("en-US", { weekday: "short", month: "short", day: "numeric" });
}
function prettyDateTime(iso) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (isNaN(d)) return iso;
  return d.toLocaleString("en-US", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });
}

function sparklineSVG(points) {
  if (!points || points.length < 2) {
    return '<div class="spark-empty">Price history builds up after more hunts.</div>';
  }
  const prices = points.map((p) => p.price);
  const min = Math.min(...prices), max = Math.max(...prices);
  const span = max - min || 1;
  const w = 300, h = 42, pad = 3;
  const coords = prices.map((p, i) => {
    const x = pad + (i / (prices.length - 1)) * (w - pad * 2);
    const y = h - pad - ((p - min) / span) * (h - pad * 2);
    return x.toFixed(1) + "," + y.toFixed(1);
  });
  return '<svg viewBox="0 0 ' + w + " " + h + '" preserveAspectRatio="none" aria-hidden="true">'
    + '<polyline points="' + coords.join(" ") + '" fill="none" stroke="#3ec6a7" stroke-width="2" stroke-linejoin="round"/>'
    + "</svg>";
}

function badges(d) {
  let out = '<span class="badge shape">' + (d.trip_type === "day" ? "DAY TRIP" : d.trip_type === "weekend" ? "WEEKEND" : "TRIP") + "</span>";
  if (d.is_standout) out += '<span class="badge standout">★ STANDOUT</span>';
  if (d.is_record_low) out += '<span class="badge record">RECORD LOW</span>';
  if (d.delta_usd != null && d.delta_usd < 0) out += '<span class="badge drop">▼ ' + money(-d.delta_usd) + " DROP</span>";
  return out;
}

function render() {
  const search = $("filter-search").value.trim().toLowerCase();
  const origin = $("filter-origin").value;
  const shape = $("filter-shape").value;
  const sort = $("filter-sort").value;
  const standoutOnly = $("filter-standout").checked;

  let deals = allDeals.filter((d) => {
    if (origin && d.origin !== origin) return false;
    if (shape && d.trip_type !== shape) return false;
    if (standoutOnly && !d.is_standout) return false;
    if (search) {
      const hay = (d.origin + " " + d.destination + " " + d.origin_city + " " + d.destination_city + " " + d.airline).toLowerCase();
      if (!hay.includes(search)) return false;
    }
    return true;
  });
  deals.sort((a, b) => {
    if (sort === "date") return a.depart_date.localeCompare(b.depart_date) || a.price_usd - b.price_usd;
    if (sort === "drop") return (a.delta_usd ?? 0) - (b.delta_usd ?? 0);
    return a.price_usd - b.price_usd;
  });

  $("empty").hidden = allDeals.length !== 0;
  $("grid").innerHTML = deals.map((d) => `
    <article class="card">
      <div class="card-top">
        <div>
          <div class="route"><span class="code">${d.origin}</span><span class="arrow">→</span><span class="code">${d.destination}</span></div>
          <div class="city">${d.origin_city} → ${d.destination_city}</div>
        </div>
        <div class="price"><div class="price-value">${money(d.price_usd)}</div><div class="price-note">round trip · ${d.source}</div></div>
      </div>
      <div class="badges">${badges(d)}</div>
      <div class="meta">
        <span><b>${prettyDate(d.depart_date)}</b> → <b>${prettyDate(d.return_date)}</b></span>
        <span>${d.airline || "Airline as returned"}${d.depart_time ? " · dep " + d.depart_time : ""}${d.return_time ? " · arr " + d.return_time : ""}</span>
        ${d.previous_price ? `<span>Previously ${money(d.previous_price)} for these dates</span>` : ""}
      </div>
      <div class="spark"><span class="spark-label">${d.origin} → ${d.destination} price history</span>${sparklineSVG(d.history)}</div>
    </article>`).join("");
  $("footer-count").textContent = deals.length + " of " + allDeals.length + " trips shown";
}

async function load() {
  try {
    const [dealsRes, statusRes] = await Promise.all([fetch("/api/deals"), fetch("/api/status")]);
    if (!dealsRes.ok) throw new Error("deals API returned " + dealsRes.status);
    const dealsData = await dealsRes.json();
    const status = statusRes.ok ? await statusRes.json() : {};
    allDeals = dealsData.deals || [];

    const origins = [...new Set(allDeals.map((d) => d.origin))].sort();
    $("filter-origin").innerHTML = '<option value="">All origins</option>' + origins.map((o) => `<option>${o}</option>`).join("");

    if (allDeals.length) {
      const cheapest = allDeals[0];
      $("stat-cheapest").textContent = money(cheapest.price_usd);
      $("stat-cheapest-route").textContent = cheapest.origin + " → " + cheapest.destination + " · " + prettyDate(cheapest.depart_date);
      for (const code of ["PVU", "SLC"]) {
        const best = allDeals.find((d) => d.origin === code);
        const el = $(code === "PVU" ? "stat-pvu" : "stat-slc");
        if (el) el.textContent = best ? money(best.price_usd) + " → " + best.destination : "—";
      }
    }
    $("stat-routes").textContent = status.routes_tracked ?? "—";
    if (status.last_run) {
      $("stat-last-hunt").textContent = prettyDateTime(status.last_run.finished_at || status.last_run.started_at);
      $("stat-run-note").textContent = status.last_run.queries + " queries · " + status.last_run.fares_found + " fares";
      $("provider-chips").innerHTML = (status.last_run.providers || []).map((p) => {
        const ok = p.circuit_state !== "open" && p.failures === 0;
        const label = p.circuit_state === "open" ? p.name + ": circuit open" : p.name + ": " + p.successes + " ok" + (p.failures ? " · " + p.failures + " failed" : "");
        return '<span class="chip ' + (ok ? "ok" : "bad") + '">' + label + "</span>";
      }).join("");
    } else {
      $("stat-last-hunt").textContent = "Never";
      $("provider-chips").innerHTML = '<span class="chip">no hunts yet</span>';
    }
    render();
  } catch (err) {
    $("error").hidden = false;
    $("error-text").textContent = String(err);
  }
}

for (const id of ["filter-search", "filter-origin", "filter-shape", "filter-sort", "filter-standout"]) {
  $(id).addEventListener("input", render);
  $(id).addEventListener("change", render);
}
load();
