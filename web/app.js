const app = document.getElementById("app");
const path = location.pathname;
// The host secret lives in the URL fragment (#host=...), which is never sent to the server.
// Old links used ?host=...; move those into the fragment so the secret stops appearing in
// server logs, history entries and Referer headers from here on.
const legacyHost = new URLSearchParams(location.search).get("host");
if (legacyHost) {
  history.replaceState(null, "", location.pathname + "#host=" + encodeURIComponent(legacyHost));
}
const hostToken = new URLSearchParams(location.hash.slice(1)).get("host") || legacyHost || "";

function esc(s) {
  return String(s || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

async function api(url, opts = {}) {
  const headers = { "Content-Type": "application/json", ...(opts.headers || {}) };
  if (hostToken) headers["X-Host-Token"] = hostToken;
  const res = await fetch(url, { ...opts, headers });
  if (res.status === 204) return null;
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || "Request failed");
  return data;
}

function renderCreate() {
  app.innerHTML = `
    <h1>PartiGo</h1>
    <p class="sub">Zero-account event invites, automatic waitlists, and potluck sign-ups in one binary.</p>
    <form id="create-form" class="panel">
      <label>Event Title</label><input name="title" required placeholder="Saturday Rooftop Tacos">
      <div class="row">
        <div><label>Host Name</label><input name="host_name" required placeholder="Aarush"></div>
        <div><label>Starts At</label><input name="starts_at" type="datetime-local" required></div>
      </div>
      <div class="row">
        <div><label>Location</label><input name="location" placeholder="123 Main St / Backyard"></div>
        <div><label>Capacity (0 = unlimited)</label><input name="capacity" type="number" min="0" value="0"></div>
      </div>
      <label>Theme</label>
      <select name="theme">
        <option value="ink">Ink</option>
        <option value="cobalt">Cobalt</option>
        <option value="sage">Sage</option>
        <option value="sunset">Sunset</option>
      </select>
      <label>Description</label><textarea name="description" rows="3" placeholder="Bring snacks or good vibes."></textarea>
      <button type="submit">Create Invite Link</button>
    </form>
  `;
  document.getElementById("create-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const fd = new FormData(e.target);
    const data = await api("/api/events", {
      method: "POST",
      body: JSON.stringify({
        title: fd.get("title"),
        host_name: fd.get("host_name"),
        starts_at: fd.get("starts_at"),
        location: fd.get("location"),
        capacity: Number(fd.get("capacity") || 0),
        theme: fd.get("theme"),
        description: fd.get("description"),
      }),
    });
    location.href = data.host_url;
  });
}

async function renderEvent(slug) {
  const data = await api(`/api/events/${slug}`);
  const { event: ev, stats, rsvps, potluck, comments, is_host } = data;
  document.body.dataset.theme = ev.theme || "ink";
  const savedEditToken = localStorage.getItem(`partigo_rsvp_${slug}`) || "";

  app.innerHTML = `
    <h1>${esc(ev.title)}</h1>
    <p class="sub">Hosted by ${esc(ev.host_name)} · ${esc(ev.starts_at)}${ev.location ? " · " + esc(ev.location) : ""}</p>
    ${ev.description ? `<p>${esc(ev.description)}</p>` : ""}
    <div class="actions">
      <button id="copy-share" class="ghost">Copy Invite Link</button>
      ${is_host ? `<button id="copy-host" class="ghost">Copy Secret Host Link</button>` : ""}
      <a class="btn ghost" href="/api/events/${esc(slug)}/event.ics">Download .ics</a>
    </div>
    <div class="stats">
      <span><strong>${stats.going_headcount}</strong> Going${ev.capacity ? ` / ${ev.capacity}` : ""}</span>
      <span><strong>${stats.maybe_count}</strong> Maybe</span>
      <span><strong>${stats.waitlist_headcount}</strong> Waitlist</span>
      <span><strong>${stats.no_count}</strong> Can't Go</span>
    </div>

    <form id="rsvp-form" class="panel">
      <h2>${savedEditToken ? "Update Your RSVP" : "RSVP"}</h2>
      <div class="row">
        <div><label>Your Name</label><input name="name" required placeholder="Alex"></div>
        <div><label>Status</label>
          <select name="status">
            <option value="going">Going</option>
            <option value="maybe">Maybe</option>
            <option value="no">Can't Go</option>
          </select>
        </div>
        <div><label>Plus Ones</label><input name="plus_ones" type="number" min="0" max="10" value="0"></div>
      </div>
      <label>Note (optional)</label><input name="note" placeholder="Arriving around 7:30">
      <button type="submit">${savedEditToken ? "Update RSVP" : "Submit RSVP"}</button>
    </form>

    <section class="panel">
      <h2>Guest List (${rsvps.length})</h2>
      <ul class="list">
        ${rsvps.map((r) => `<li><div><strong>${esc(r.name)}</strong>${r.plus_ones ? ` (+${r.plus_ones})` : ""}${r.note ? `<div class="note">${esc(r.note)}</div>` : ""}</div><span class="pill ${esc(r.status)}">${esc(r.status)}</span></li>`).join("") || "<li class='note'>No RSVPs yet.</li>"}
      </ul>
    </section>

    <section class="panel">
      <h2>Potluck Sign-Up</h2>
      <ul class="list">
        ${potluck.map((p) => `<li><div><strong>${esc(p.title)}</strong> <span class="note">(${esc(p.category)})</span></div><div>${p.claimed_by ? `<span class="pill going">Claimed by ${esc(p.claimed_by)}</span>` : `<button class="ghost claim-btn" data-id="${p.id}">Claim</button>`}</div></li>`).join("") || "<li class='note'>No dishes listed yet.</li>"}
      </ul>
      <form id="potluck-form" style="margin-top:14px">
        <div class="row">
          <input name="title" required placeholder="Add dish (e.g. Chips & Salsa)">
          <input name="category" placeholder="Category" value="Food">
        </div>
        <button type="submit" class="ghost">Add Potluck Item</button>
      </form>
    </section>

    <section class="panel">
      <h2>Guest Wall</h2>
      <form id="comment-form">
        <div class="row">
          <input name="author" required placeholder="Your name">
          <input name="body" required placeholder="Say something...">
        </div>
        <button type="submit" class="ghost">Post Note</button>
      </form>
      <ul class="list" style="margin-top:12px">
        ${comments.map((c) => `<li><div><strong>${esc(c.author)}:</strong> ${esc(c.body)}</div></li>`).join("") || "<li class='note'>No notes yet.</li>"}
      </ul>
    </section>
  `;

  document.getElementById("copy-share").onclick = () => navigator.clipboard.writeText(`${location.origin}/e/${slug}`);
  const copyHost = document.getElementById("copy-host");
  if (copyHost) copyHost.onclick = () => navigator.clipboard.writeText(location.href);

  document.getElementById("rsvp-form").onsubmit = async (e) => {
    e.preventDefault();
    const fd = new FormData(e.target);
    const payload = { name: fd.get("name"), status: fd.get("status"), plus_ones: Number(fd.get("plus_ones") || 0), note: fd.get("note") };
    if (savedEditToken) {
      await api(`/api/rsvps/${savedEditToken}`, { method: "PUT", body: JSON.stringify(payload) });
    } else {
      const res = await api(`/api/events/${slug}/rsvp`, { method: "POST", body: JSON.stringify(payload) });
      localStorage.setItem(`partigo_rsvp_${slug}`, res.edit_token);
    }
    renderEvent(slug);
  };

  document.getElementById("potluck-form").onsubmit = async (e) => {
    e.preventDefault();
    const fd = new FormData(e.target);
    await api(`/api/events/${slug}/potluck`, { method: "POST", body: JSON.stringify({ title: fd.get("title"), category: fd.get("category") }) });
    renderEvent(slug);
  };

  document.querySelectorAll(".claim-btn").forEach((btn) => {
    btn.onclick = async () => {
      const name = prompt("Your name to claim this dish:");
      if (!name) return;
      await api(`/api/potluck/${btn.dataset.id}/claim`, { method: "POST", body: JSON.stringify({ name }) });
      renderEvent(slug);
    };
  });

  document.getElementById("comment-form").onsubmit = async (e) => {
    e.preventDefault();
    const fd = new FormData(e.target);
    await api(`/api/events/${slug}/comments`, { method: "POST", body: JSON.stringify({ author: fd.get("author"), body: fd.get("body") }) });
    renderEvent(slug);
  };
}

if (path.startsWith("/e/")) {
  renderEvent(path.slice(3).replace(/\/$/, "")).catch((err) => { app.innerHTML = `<p>${esc(err.message)}</p>`; });
} else {
  renderCreate();
}
