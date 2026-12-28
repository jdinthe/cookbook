// Small enhancements; every page works without them.
(function () {
  "use strict";
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => Array.from(el.querySelectorAll(s));

  document.addEventListener("DOMContentLoaded", () => {
    // Messages: close with the ×; "saved" ones also go after 5 seconds. Drop them
    // from the address so a reload doesn't show them again.
    const url = new URL(location.href);
    if (["flash", "error", "not"].some((p) => url.searchParams.has(p))) {
      url.searchParams.delete("flash");
      url.searchParams.delete("error");
      url.searchParams.delete("not"); // home page: the pick to skip this time
      history.replaceState(null, "", url.pathname + (url.search || "") + url.hash);
    }
    const dismiss = (n) => {
      n.classList.add("leaving");
      setTimeout(() => n.remove(), 220);
    };
    $$("[data-dismiss]").forEach((b) => b.addEventListener("click", () => dismiss(b.closest(".notice"))));
    $$("[data-autodismiss]").forEach((n) => {
      const ring = $(".countdown circle", n);
      if (ring) ring.addEventListener("animationend", () => dismiss(n));
    });

    // Theme: follow the system until someone picks; then remember it.
    const root = document.documentElement;
    $$("[data-theme-toggle]").forEach((b) => b.addEventListener("click", () => {
      const dark = root.dataset.theme
        ? root.dataset.theme === "dark"
        : matchMedia("(prefers-color-scheme: dark)").matches;
      const next = dark ? "light" : "dark";
      root.dataset.theme = next;
      localStorage.setItem("theme", next);
    }));

    // Filters search as soon as they change.
    $$("form[data-autosubmit]").forEach((f) => {
      $$("select", f).forEach((s) => s.addEventListener("change", () => {
        // Leave empty fields out of the URL.
        $$("select, input", f).forEach((el) => { el.disabled = el.value === "" ? true : el.disabled; });
        f.submit();
      }));
    });

    // Rating without a page load. Tapping the current rating clears it.
    $$("form.rating").forEach((f) => {
      f.addEventListener("click", async (e) => {
        const b = e.target.closest("button.star");
        if (!b) return;
        e.preventDefault();
        const current = Number(f.dataset.rating || 0);
        let n = Number(b.value);
        if (n === current) n = 0;
        const body = new FormData();
        body.set("rating", n);
        const res = await fetch(f.action, { method: "POST", body, headers: { "X-Requested-With": "fetch" } });
        if (!res.ok) { f.submit(); return; }
        f.dataset.rating = n;
        $$("button.star", f).forEach((s) => {
          s.classList.toggle("on", Number(s.value) <= n);
          s.setAttribute("aria-pressed", Number(s.value) === n ? "true" : "false");
        });
        const label = $(".rating-label", f);
        if (label) label.textContent = n ? "Your rating" : "Not rated yet";
      });
    });

    // Gallery: show a photo from the strip in the main spot.
    $$("[data-gallery]").forEach((g) => {
      const main = $(".gallery-main", g);
      $$(".gallery-strip a", g).forEach((a) => a.addEventListener("click", (e) => {
        e.preventDefault();
        main.src = a.dataset.full;
        $$(".gallery-strip a", g).forEach((x) => x.removeAttribute("aria-current"));
        a.setAttribute("aria-current", "true");
      }));
    });

    // Fold long headnotes; short ones stay as they are.
    $$("[data-collapse]").forEach((box) => {
      const text = $(".headnote-text", box);
      const more = $(".show-more", box);
      box.classList.add("collapsed");
      if (text.scrollHeight <= text.clientHeight + 24) { // fits in about four lines: don't fold
        box.classList.remove("collapsed");
        return;
      }
      more.hidden = false;
      more.addEventListener("click", () => {
        const open = box.classList.toggle("collapsed") === false;
        more.textContent = open ? "Show less" : "Show more";
        more.setAttribute("aria-expanded", open ? "true" : "false");
      });
    });

    // Cross off ingredients while cooking.
    $$("[data-checklist] li").forEach((li) => li.addEventListener("click", () => li.classList.toggle("done")));

    // Keep the screen on while cooking.
    const wake = $("[data-wakelock]");
    if (wake && "wakeLock" in navigator) {
      let lock = null;
      wake.hidden = false;
      const set = (on) => {
        wake.textContent = on ? "Screen stays on ✓" : "Keep screen on";
        wake.classList.toggle("button-quiet", !on);
      };
      const request = async () => {
        try {
          lock = await navigator.wakeLock.request("screen");
          set(true);
          lock.addEventListener("release", () => { if (document.visibilityState === "visible") { lock = null; set(false); } });
        } catch (err) { set(false); }
      };
      wake.addEventListener("click", async () => {
        if (lock) { const l = lock; lock = null; await l.release(); set(false); } else { request(); }
      });
      // The browser drops the lock when the tab is hidden; take it back.
      document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "visible" && wake.textContent.includes("✓")) request();
      });
    }

    $$("[data-print]").forEach((b) => b.addEventListener("click", () => window.print()));

    // Shopping lists: cross lines off as you go. Saved right away, so the
    // other phone sees it on its next load.
    const shop = $("[data-list]");
    if (shop) {
      const count = () => {
        const progress = $("[data-progress]");
        if (!progress) return;
        const boxes = $$("input[data-key]", shop);
        progress.textContent = `${boxes.filter((b) => b.checked).length} of ${boxes.length} crossed off`;
      };
      shop.addEventListener("change", async (e) => {
        const box = e.target.closest("input[data-key]");
        if (!box) return;
        const li = box.closest("li");
        const show = (on) => { box.checked = on; li.classList.toggle("done", on); count(); };
        // Crossed-off lines sink below what's left; back above when unchecked.
        // A short pause first, so the line doesn't vanish from under a finger.
        const settle = () => setTimeout(() => {
          const ul = li.parentElement;
          if (!ul) return;
          if (box.checked) {
            ul.appendChild(li);
          } else {
            ul.insertBefore(li, $(":scope > li.done", ul));
          }
        }, 450);
        const on = box.checked;
        show(on);
        settle();
        try {
          const res = await fetch(`/lists/${shop.dataset.list}/check`, {
            method: "POST",
            headers: { "X-Requested-With": "fetch" },
            body: new URLSearchParams({ key: box.dataset.key, on: on ? "1" : "0" }),
          });
          if (!res.ok) throw new Error(res.status);
        } catch (err) {
          show(!on);
          settle();
          alert("Couldn't save that. Check the connection and try again.");
        }
      });
      // Coming back to the tab: pick up what the other person crossed off.
      document.addEventListener("visibilitychange", async () => {
        if (document.visibilityState !== "visible") return;
        try {
          const doc = new DOMParser().parseFromString(await (await fetch(location.pathname)).text(), "text/html");
          const fresh = $("[data-list]", doc);
          if (fresh) shop.innerHTML = fresh.innerHTML;
        } catch (err) { /* keep what's on screen */ }
      });
    }

    // Copy a list as Markdown, ready to paste into Obsidian.
    $$("[data-copy]").forEach((b) => {
      if (!navigator.clipboard) return;
      b.hidden = false;
      b.addEventListener("click", async () => {
        const text = () => fetch(b.dataset.copy).then((r) => r.text());
        const label = b.textContent;
        try {
          if (window.ClipboardItem) {
            // Safari only allows this while the click is still fresh, so hand it the promise.
            await navigator.clipboard.write([new ClipboardItem({ "text/plain": text().then((t) => new Blob([t], { type: "text/plain" })) })]);
          } else {
            await navigator.clipboard.writeText(await text());
          }
          b.textContent = "Copied ✓";
        } catch (err) {
          b.textContent = "Couldn't copy";
        }
        setTimeout(() => { b.textContent = label; }, 2000);
      });
    });

    // Confirm before deleting.
    document.addEventListener("submit", (e) => {
      const f = e.target.closest("form[data-confirm]");
      if (f && !confirm(f.dataset.confirm)) e.preventDefault();
    });

    // Needs review: while Claude reads, fetch the page every few seconds and
    // swap in just the list, so the scroll position and open sections stay.
    const live = $("#review[data-live]");
    if (live) {
      const tick = async () => {
        if (live.dataset.live !== "1") return;
        if (document.visibilityState === "visible") {
          try {
            const res = await fetch(location.pathname, { headers: { "X-Requested-With": "fetch" } });
            const doc = new DOMParser().parseFromString(await res.text(), "text/html");
            const next = $("#review", doc);
            if (next && next.innerHTML !== live.innerHTML) {
              const open = $("#waiting", live)?.open;
              live.innerHTML = next.innerHTML;
              live.dataset.live = next.dataset.live;
              const w = $("#waiting", live);
              if (w && open) w.open = true;
              const count = $(".review-link .count"), nextCount = $(".review-link .count", doc);
              if (count && nextCount) count.textContent = nextCount.textContent;
            }
          } catch (err) { /* try again next tick */ }
        }
        setTimeout(tick, 4000);
      };
      setTimeout(tick, 4000);
    }

    // Checkboxes that remember their last setting on this device.
    $$("input[data-remember]").forEach((c) => {
      const key = "remember:" + c.dataset.remember;
      c.checked = localStorage.getItem(key) === "1";
      c.addEventListener("change", () => localStorage.setItem(key, c.checked ? "1" : "0"));
    });

    // Upload as soon as photos are picked.
    $$("input[data-autoupload]").forEach((i) => i.addEventListener("change", () => {
      if (i.files.length) {
        const label = i.closest("label");
        if (label) label.firstChild.textContent = "Uploading…";
        i.form.submit();
      }
    }));

    // Drop PDFs onto the import box.
    $$("[data-dropzone]").forEach((z) => {
      const input = $("input[type=file]", z);
      ["dragenter", "dragover"].forEach((t) => z.addEventListener(t, (e) => { e.preventDefault(); z.classList.add("over"); }));
      ["dragleave", "drop"].forEach((t) => z.addEventListener(t, () => z.classList.remove("over")));
      z.addEventListener("drop", (e) => {
        e.preventDefault();
        if (!e.dataTransfer.files.length) return;
        input.files = e.dataTransfer.files;
        input.dispatchEvent(new Event("change"));
      });
    });

    // Tag suggestions add to the tag field.
    const tagInput = $("[data-tag-input]");
    if (!tagInput) return;
    $$("[data-add-tag]").forEach((b) => b.addEventListener("click", () => {
      const tags = tagInput.value.split(",").map((t) => t.trim()).filter(Boolean);
      const t = b.dataset.addTag;
      if (!tags.some((x) => x.toLowerCase() === t.toLowerCase())) tags.push(t);
      tagInput.value = tags.join(", ");
    }));
  });
})();
