// go-daw mixer client. Deliberately small: the server renders all structure;
// this script only (1) sends parameter changes, (2) paints meters from the
// SSE stream, and (3) drives transport/scene/module actions. Structural
// changes reload the page so the server stays the single source of truth.
(function () {
  "use strict";

  // ---- helpers -------------------------------------------------------------

  // tabId names this page load in every POST (X-Tab-Id) so the server can tag
  // the changes it pushes back over SSE with their origin (web/push.go). A
  // tab uses it to skip the echo of a control it just moved itself. Lowercase
  // base-36, which is all the server accepts.
  var tabId = Math.random().toString(36).slice(2, 12) || "tab";

  // ---- status toasts --------------------------------------------------------
  // Every failed request used to end at console.error, so a WAV that would
  // not load, a module that would not add, or a REC refused by the server
  // simply did nothing on screen. toast() is the one place the page talks
  // back. The container is created lazily (no server markup needed) and is
  // an aria-live region so screen readers announce messages too.
  var toastBox = null;
  var lastToast = "", lastToastAt = 0;

  function toast(msg, kind) {
    // Collapse repeats: a slider dragged against a failing endpoint fires
    // dozens of identical errors a second, and one message says it all.
    var now = Date.now();
    if (msg === lastToast && now - lastToastAt < 2000) return;
    lastToast = msg;
    lastToastAt = now;

    if (!toastBox) {
      toastBox = document.createElement("div");
      toastBox.id = "toasts";
      toastBox.setAttribute("role", "status");
      toastBox.setAttribute("aria-live", "polite");
      document.body.appendChild(toastBox);
    }
    var t = document.createElement("div");
    t.className = "toast";
    t.dataset.kind = kind || "info";
    t.textContent = msg;
    toastBox.appendChild(t);
    while (toastBox.children.length > 4) toastBox.removeChild(toastBox.firstChild);
    // Errors linger longer: they usually need reading, not just noticing.
    setTimeout(function () { if (t.parentNode) t.parentNode.removeChild(t); },
      kind === "error" || kind === "warn" ? 9000 : 4500);
  }

  // Structural changes reload the page, which would wipe a toast raised
  // just before it (e.g. "scene recalled, but bank X is missing"). These
  // helpers carry messages across the reload in sessionStorage and replay
  // them once the new page is up.
  function reloadWith(msgs) {
    if (msgs && msgs.length) {
      try { sessionStorage.setItem("pending-toasts", JSON.stringify(msgs)); } catch (_) {}
    }
    location.reload();
  }
  (function replayPendingToasts() {
    var raw = null;
    try {
      raw = sessionStorage.getItem("pending-toasts");
      sessionStorage.removeItem("pending-toasts");
    } catch (_) {}
    if (!raw) return;
    try {
      JSON.parse(raw).forEach(function (m) { toast(m.text, m.kind); });
    } catch (_) {}
  })();

  // post sends a JSON body and resolves with the Response either way, so
  // callers keep their `if (r.ok)` shape. What changed:
  //  - a non-2xx reply is shown as a toast with the server's own message
  //    (read from a clone, so callers can still read the body themselves);
  //  - a network failure (server stopped) resolves to a stand-in {ok:false}
  //    response instead of an unhandled rejection, and says so on screen.
  // opts.quiet suppresses the toast for callers that report on their own.
  function post(url, body, opts) {
    var quiet = opts && opts.quiet;
    return fetch(url, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Tab-Id": tabId },
      body: JSON.stringify(body || {}),
    }).then(function (r) {
      if (!r.ok) {
        r.clone().text().then(function (t) {
          console.error("POST", url, r.status, t);
          if (!quiet) toast((t || ("HTTP " + r.status)).slice(0, 300), "error");
        });
      }
      return r;
    }, function (err) {
      console.error("POST", url, err);
      if (!quiet) toast("Can't reach the go-daw server. Is it still running?", "error");
      return {
        ok: false, status: 0,
        json: function () { return Promise.resolve({}); },
        text: function () { return Promise.resolve(""); },
      };
    });
  }

  function baseName(p) {
    var s = String(p || "");
    return s.slice(Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\")) + 1);
  }

  // Log-scaled sliders run 0..1000 and carry data-min/data-max; this mirrors
  // the Go-side mapping exactly so initial positions and live values agree.
  function sliderValue(el) {
    var v = parseFloat(el.value);
    if (el.dataset.log === "1") {
      var min = parseFloat(el.dataset.min), max = parseFloat(el.dataset.max);
      return min * Math.pow(max / min, v / 1000);
    }
    return v;
  }

  function fmt(v) {
    return Math.abs(v) >= 100 ? v.toFixed(0) : v.toFixed(1);
  }

  // Console readouts are unit-aware: a pan sits at "L45", a filter at "1.2k",
  // a trim at "-6.0". The format is chosen from the parameter's last dotted
  // segment ("eq2.freq" -> "freq"). This mirrors readoutText/paramKind in
  // web/ui/controls.go exactly — the server prints the initial value and this
  // reprints it after a drag, so the two must agree or the number will jump on
  // first touch. Change one, change the other.
  function fmtParam(v, param) {
    var name = String(param || "");
    var dot = name.lastIndexOf(".");
    if (dot >= 0) name = name.slice(dot + 1);

    switch (name) {
      case "pan":
        var n = Math.round(Math.abs(v) * 100);
        if (n < 1) return "C";
        return (v < 0 ? "L" : "R") + n;
      case "freq": // kHz from what prints as 1000 (see readoutText)
        return Math.round(v) >= 1000 ? (v / 1000).toFixed(1) + "k" : v.toFixed(0);
      case "gain":
      case "makeup":
        return (v >= 0 ? "+" : "") + v.toFixed(1);
      case "ratio":
        return v.toFixed(1) + ":1";
      case "q":
        return v.toFixed(2);
      case "attack":
      case "release":
      case "hold":
      case "predelay":
        return v >= 100 ? v.toFixed(0) : v.toFixed(1);
      case "mix":
      case "decay":
      case "damp":
        return (v * 100).toFixed(0) + "%";
    }
    return fmt(v);
  }

  // Paint the travelled portion of a slot. Native range inputs expose no hook
  // for "behind the cap", so the track gradient stops at --f: a unitless 0..1
  // the stylesheet multiplies by a calc() length (see main.styl). The server
  // renders the same property inline, so this only has to keep it current.
  function setFill(el) {
    var min = parseFloat(el.min), max = parseFloat(el.max);
    if (!isFinite(min) || !isFinite(max) || max === min) return;
    var f = (parseFloat(el.value) - min) / (max - min);
    el.style.setProperty("--f", Math.max(0, Math.min(1, f)).toFixed(4));
  }

  // Debounce per control key: sliders emit dozens of input events per second;
  // 30ms trailing-edge coalescing keeps the param feel instant while capping
  // request rate.
  var pending = {};
  function debounced(key, fn) {
    if (pending[key]) clearTimeout(pending[key]);
    pending[key] = setTimeout(function () { delete pending[key]; fn(); }, 30);
  }

  function updateReadout(el, value) {
    setFill(el);
    // The spoken value moves with the visible one (N-044): a log slider's
    // raw value is 0..1000, which means nothing read aloud.
    el.setAttribute("aria-valuetext", fmtValueText(value, el.dataset.param, el.dataset.unit));
    var wrap = el.closest(".ctl") || el.closest(".fader-wrap");
    if (!wrap) return;
    var ro = wrap.querySelector(".readout");
    if (ro) ro.textContent = fmtParam(value, el.dataset.param);
  }

  // fmtValueText mirrors valueText in web/ui/controls.go: the readout plus
  // its unit, pan spelled out. A module param's declared unit (data-unit)
  // wins over the inferred one. Change both together.
  function fmtValueText(v, param, unit) {
    var ro = fmtParam(v, param);
    if (unit) return ro + " " + unit;
    var name = String(param || "");
    var dot = name.lastIndexOf(".");
    if (dot >= 0) name = name.slice(dot + 1);
    if (name === "position") return Math.round(v * 100) + "% toward B"; // crossfade (N-026)
    switch (name) {
      case "pan":
        if (ro === "C") return "center";
        return (ro[0] === "L" ? "left " : "right ") + ro.slice(1);
      case "freq":
        return ro + " Hz";
      case "gain":
      case "makeup":
        return ro + " dB";
      case "attack":
      case "release":
      case "hold":
      case "predelay":
        return ro + " ms";
      case "threshold":
      case "level":
      case "hysteresis":
      case "knee":
        return ro + " dB";
    }
    return ro;
  }

  // paintSoloClear lights the transport's SOLO key while any strip is
  // soloed (N-033): the speakers are then on the solo bus, not the mix.
  function paintSoloClear() {
    var key = document.getElementById("solo-clear");
    if (key) setPressed(key, !!document.querySelector('.solo-btn[data-on="1"]'));
  }

  // setPressed sets a latching key's state: data-on for the lamp, and
  // aria-pressed so assistive tech hears a toggle and its state (N-044).
  function setPressed(el, on) {
    el.dataset.on = on ? "1" : "0";
    el.setAttribute("aria-pressed", on ? "true" : "false");
  }

  // ---- parameter dispatch --------------------------------------------------

  function sendParam(el) {
    var t = el.dataset.target, id = el.dataset.id, param = el.dataset.param;
    var value = el.type === "checkbox" ? (el.checked ? 1 : 0) : sliderValue(el);
    if (el.type === "range") {
      updateReadout(el, value);
      mirrorControl(el, value);
    }

    // Inserts are keyed by instance ID (data-mid, N-043), not position.
    var key = ctlKey(t, id, el.dataset.mid || el.dataset.idx || "", param);
    debounced(key, function () {
      var req;
      markSent(key);
      if (t === "ch") {
        req = post("/api/channel/" + id + "/param", { name: param, value: value });
      } else if (t === "grp") {
        req = post("/api/group/" + id + "/param", { name: param, value: value });
      } else if (t === "master") {
        req = post("/api/master/param", { name: param, value: value });
      } else if (t === "src") {
        req = post("/api/channel/" + id + "/source-param", { name: param, value: value });
      } else if (t === "mod") {
        // mid names the instance; the server refuses (409) if another tab
        // removed it, instead of setting whatever module now sits at index.
        req = post("/api/channel/" + id + "/module/param",
          { index: parseInt(el.dataset.idx, 10), mid: midOf(el), id: param, value: value });
      }
      // A refused toggle goes back to what the console still has, instead
      // of showing a state that never took (N-042). Sliders are left where
      // the hand put them: the toast says the move failed, and the next
      // drag retries.
      if (req && el.type === "checkbox") {
        req.then(function (r) { if (!r.ok) el.checked = !value; });
      }
    });
  }

  // mirrorControl moves this tab's other controls for the same param along
  // with el (N-026: the crossfader panel and the strip's cross_fader
  // position slider). Other tabs get the server's push, but this tab skips
  // its own echo by key, so its twins would otherwise stay put.
  function mirrorControl(el, value) {
    var sel = '[data-target="' + el.dataset.target + '"][data-param="' + CSS.escape(el.dataset.param) + '"]';
    if (el.dataset.id) sel += '[data-id="' + el.dataset.id + '"]';
    if (el.dataset.mid) sel += '[data-mid="' + el.dataset.mid + '"]';
    document.querySelectorAll(sel).forEach(function (o) {
      if (o === el || o.type !== "range") return;
      o.value = sliderPos(o, value);
      updateReadout(o, value);
    });
  }

  // midOf reads an insert's instance ID (0 when absent, which the server
  // treats as "use index").
  function midOf(el) { return parseInt(el.dataset.mid || "0", 10) || 0; }

  // ctlKey names one control the way the server's pushed changes do
  // (target/id/module instance ID/param), shared by sendParam's debounce,
  // the sent-echo check and applyCtl.
  function ctlKey(t, id, idx, param) {
    return t + "/" + id + "/" + idx + "/" + param;
  }

  // sentAt records when this tab last posted each control. The server's
  // push of that change comes back to this tab too (it has to: a linked
  // module param moves *other* controls here), and applying it to the
  // control just sent would yank a slider that is still being dragged back
  // to where it was 30 ms ago. Two seconds covers a slow round trip.
  var sentAt = {};
  function markSent(key) { sentAt[key] = Date.now(); }
  function sentRecently(key) { return Date.now() - (sentAt[key] || 0) < 2000; }

  document.addEventListener("input", function (e) {
    var el = e.target;
    if (el.dataset && el.dataset.param && el.type === "range") sendParam(el);
  });
  document.addEventListener("change", function (e) {
    var el = e.target;
    if (el.dataset && el.dataset.param && el.type === "checkbox") sendParam(el);
  });

  // ---- clicks: mute, record, scenes, modules -------------------------------

  // Record count-in: one bar of clicks at the metronome's tempo and meter
  // before record/start engages, mirroring the tutorial's count-in flow —
  // the pace is in the player's ear before the take begins. While the
  // metronome runs, the count-in ends on its next bar line instead, ½ to 1½
  // bars away (startCountIn), so the take starts on the grid the player
  // hears, and follows a tempo or meter change made during the count.
  // recCount is the pending count-in's schedule, kept here so a second REC
  // press can cancel it. Non-null doubles as the "counting in" flag, which
  // also keeps the SSE meter paint from wiping the countdown text. It was
  // an array of timer ids (recCountTimers) until the schedule started
  // re-aiming its own timer on each frame (N-060).
  var recCount = null;

  // reportTake tells the player where the bounce went, and says plainly when
  // the take is damaged: blocks dropped because the disk fell behind (each
  // written as silence in place, an audible gap that keeps the timeline) or
  // a write error that ended the file early.
  //
  // A lesson take (N-013) also wrote a .mid of the notes, named in d.midi,
  // whether the tutorial or REC ended it; d.midiError says it could not be
  // written (the WAV is fine).
  function reportTake(d) {
    if (!d || !d.path) return;
    var msg = "Saved " + baseName(d.path) + (d.midi ? " + " + baseName(d.midi) : "") +
      " (" + (d.seconds || 0).toFixed(1) + " s)";
    var kind = "ok";
    if (d.midiError) {
      msg += ". The MIDI file could not be written: " + d.midiError;
      kind = "warn";
    }
    if (d.dropped) {
      msg += ". " + d.dropped + " block" + (d.dropped === 1 ? "" : "s") +
        " written as silence (the disk could not keep up)";
      kind = "warn";
    }
    if (d.error) {
      msg += ". Recording stopped early: " + d.error;
      kind = "error";
    }
    toast(msg, kind);
  }

  function cancelRecCountIn() {
    if (recCount) recCount.cancel();
    recCount = null;
    var rt = document.getElementById("rec-time");
    if (rt) rt.textContent = "";
  }

  document.addEventListener("click", function (e) {
    var el = e.target;

    // MUTE and SOLO keys (SOLO on channels only, N-033) share one path:
    // the key's data-param names what it toggles.
    if (el.classList.contains("mute-btn") || el.classList.contains("solo-btn")) {
      var on = el.dataset.on === "1" ? 0 : 1;
      var param = el.dataset.param;
      setPressed(el, on);
      var t = el.dataset.target, id = el.dataset.id;
      var url = t === "ch" ? "/api/channel/" + id + "/param" : "/api/group/" + id + "/param";
      markSent(ctlKey(t, id, "", param));
      if (param === "solo") paintSoloClear();
      // Optimistic, so the key answers at once; rolled back if the server
      // refuses, so the button never shows a state the console doesn't have.
      post(url, { name: param, value: on }).then(function (r) {
        if (!r.ok) {
          setPressed(el, !on);
          if (param === "solo") paintSoloClear();
        }
      });
      return;
    }

    // Clear every solo at once (the transport's lit SOLO key). Each strip's
    // key goes through its own post, so pushes, rollback and other tabs
    // behave exactly as for a click on each SOLO.
    if (el.id === "solo-clear") {
      document.querySelectorAll('.solo-btn[data-on="1"]').forEach(function (b) { b.click(); });
      return;
    }

    if (el.id === "rec-btn") {
      if (recCount) {
        // Pressing REC mid-count aborts the take before it starts;
        // shift-click instead skips the rest of the bar and falls
        // through to record immediately.
        cancelRecCountIn();
        if (!e.shiftKey) return;
      }
      if (el.dataset.on === "1") {
        post("/api/record/stop").then(function (r) {
          if (!r.ok) return;
          setPressed(el, false);
          return r.json().then(reportTake);
        });
      } else if (e.shiftKey) {
        // Shift-click bypasses the count-in — instant record, e.g. to
        // capture something already playing.
        post("/api/record/start").then(function (r) { if (r.ok) setPressed(el, true); });
      } else {
        // The count-in's timing, clicks and running-metronome rule live in
        // startCountIn, shared with the tutorial. With the metronome
        // running, the take starts on one of its bar lines (N-057), found
        // again on every frame (N-060). Previous scheme, kept for
        // reference: a bar of timers from the press, whatever the
        // metronome's phase:
        //   for (i = 0; i < beats; i++) setTimeout(click+text, i * iv);
        //   setTimeout(record/start, beats * iv);
        var recTimeEl = document.getElementById("rec-time");
        recCount = startCountIn(function (left) {
          if (recTimeEl) recTimeEl.textContent = "in " + left;
        }, function () {
          recCount = null;
          post("/api/record/start").then(function (r) { if (r.ok) setPressed(el, true); });
        });
      }
      return;
    }

    if (el.id === "scene-save") {
      var name = document.getElementById("scene-name").value.trim();
      if (!name) return toast("Enter a scene name first", "warn");
      // Saving over an existing name replaces that mix for good; ask first.
      var exists = Array.prototype.some.call(
        document.getElementById("scene-list").options,
        function (o) { return o.value === name; });
      if (exists && !confirm('Replace the saved scene "' + name + '" with the current mix?')) return;
      post("/api/scene/save", { name: name }).then(function (r) {
        if (r.ok) reloadWith([{ text: 'Scene "' + name + '" saved', kind: "ok" }]);
      });
      return;
    }
    if (el.id === "scene-recall") {
      var sel = document.getElementById("scene-list").value;
      if (!sel) return;
      post("/api/scene/recall", { name: sel }).then(function (r) {
        if (!r.ok) return;
        // The server lists what it could not restore (a bank or WAV no
        // longer on disk, a plugin not loaded); show it after the reload
        // so a silent channel is explained instead of mysterious.
        return r.json().then(function (d) {
          var msgs = [{ text: 'Scene "' + sel + '" recalled', kind: "ok" }];
          (d.warnings || []).forEach(function (w) { msgs.push({ text: w, kind: "warn" }); });
          reloadWith(msgs);
        });
      });
      return;
    }
    if (el.id === "scene-delete") {
      var del = document.getElementById("scene-list").value;
      if (!del) return;
      if (!confirm('Delete the saved scene "' + del + '"? This cannot be undone.')) return;
      post("/api/scene/delete", { name: del }).then(function (r) {
        if (r.ok) reloadWith([{ text: 'Scene "' + del + '" deleted', kind: "ok" }]);
      });
      return;
    }

    if (el.dataset && el.dataset.role === "mod-remove") {
      post("/api/channel/" + el.dataset.id + "/module/remove",
        { index: parseInt(el.dataset.idx, 10), mid: midOf(el) }).then(function (r) {
        if (r.ok) location.reload();
      });
      return;
    }

    // MIDI transport buttons map directly onto the player's play/pause/stop
    // events; state feedback comes back through the SSE meter stream rather
    // than optimistic toggling, so the buttons always show the real state.
    if (el.dataset && (el.dataset.role === "midi-play" || el.dataset.role === "midi-pause" || el.dataset.role === "midi-stop")) {
      post("/api/channel/" + el.dataset.id + "/midi",
        { action: el.dataset.role.replace("midi-", "") });
      return;
    }

    // (The WAV path box and its Load button are gone: N-039 made the WAV
    // source a select over samples/ and recordings/, handled on "change".)
  });

  document.addEventListener("change", function (e) {
    var el = e.target;
    if (!el.dataset) return;

    if (el.dataset.role === "source-select") {
      var id = el.dataset.id, type = el.value;
      showSourceRows(id, type);
      var body = { type: type };
      if (type === "wav") {
        // Immediate install like sfont/midi (N-039): the wav option is
        // disabled unless samples/ or recordings/ holds a WAV, so the file
        // select has a value; the first file is loaded and can be changed.
        var wSel = document.querySelector('select[data-role="wav-file"][data-id="' + id + '"]');
        if (!wSel || !wSel.value) return;
        body.path = wSel.value;
      }
      if (type === "sfont") {
        // The bank select always has a value (the option is disabled when no
        // banks exist), so the source can install immediately on selection.
        var bankSel = document.querySelector('select[data-role="sfont-bank"][data-id="' + id + '"]');
        var progSel = document.querySelector('select[data-role="sfont-program"][data-id="' + id + '"]');
        if (!bankSel || !bankSel.value) return;
        body.path = bankSel.value;
        body.program = progSel ? parseInt(progSel.value, 10) : 0;
      }
      if (type === "synth") {
        // Carry the preset select into the install, mirroring sfont's
        // program: a preset picked before switching the source isn't lost.
        var presetSel = document.querySelector('select[data-role="synth-preset"][data-id="' + id + '"]');
        body.preset = presetSel ? parseInt(presetSel.value, 10) : 0;
      }
      if (type === "midi") {
        // Same immediate-install contract: the midi option is disabled unless
        // both a bank and at least one song exist, so the selects have values.
        var mBankSel = document.querySelector('select[data-role="midi-bank"][data-id="' + id + '"]');
        var mFileSel = document.querySelector('select[data-role="midi-file"][data-id="' + id + '"]');
        if (!mBankSel || !mBankSel.value || !mFileSel || !mFileSel.value) return;
        body.bank = mBankSel.value;
        body.path = mFileSel.value;
      }
      post("/api/channel/" + id + "/source", body).then(function (r) {
        if (r.ok) location.reload();
      });
    }

    // Bank switch = structural change (new sample set, new synthesizer), so it
    // rebuilds the source and reloads. Program switch is live: it rides the
    // synth's event ring and never interrupts sounding notes.
    if (el.dataset.role === "sfont-bank") {
      var sfId = el.dataset.id;
      var sfProg = document.querySelector('select[data-role="sfont-program"][data-id="' + sfId + '"]');
      // Carry the live drums/kit state into the rebuild — the server accepts a
      // full SourceState, so a bank switch mid-drum-session keeps the player on
      // the same kit instead of silently resetting to the melodic program.
      var sfDrums = document.querySelector('input[data-target="src"][data-id="' + sfId + '"][data-param="sfont.drums"]');
      var sfKit = document.querySelector('select[data-role="sfont-kit"][data-id="' + sfId + '"]');
      var sfFx = document.querySelector('input[data-target="src"][data-id="' + sfId + '"][data-param="sfont.fx"]');
      post("/api/channel/" + sfId + "/source", {
        type: "sfont",
        path: el.value,
        program: sfProg ? parseInt(sfProg.value, 10) : 0,
        drums: sfDrums ? sfDrums.checked : false,
        drumKit: sfKit ? parseInt(sfKit.value, 10) : 0,
        fxOff: sfFx ? !sfFx.checked : false, // N-015: the bank FX choice survives too
      }).then(function (r) { if (r.ok) location.reload(); });
    }
    // WAV file switch rebuilds the source (a new file to decode), the
    // sfont-bank pattern. Only meaningful while the channel is on wav: the
    // row is hidden otherwise, but guard anyway so a stray change can't
    // swap an sfont channel to WAV behind the source select's back.
    if (el.dataset.role === "wav-file") {
      var wId = el.dataset.id;
      var wSrc = document.querySelector('select[data-role="source-select"][data-id="' + wId + '"]');
      if (wSrc && wSrc.value === "wav") {
        post("/api/channel/" + wId + "/source", { type: "wav", path: el.value })
          .then(function (r) { if (r.ok) location.reload(); });
      }
    }
    // Synth preset switch is live like sfont-program: it rides the synth's
    // event ring and applies to the next note struck, so no rebuild/reload.
    if (el.dataset.role === "synth-preset") {
      markSent(ctlKey("src", el.dataset.id, "", "synth.preset"));
      post("/api/channel/" + el.dataset.id + "/source-param",
        { name: "synth.preset", value: parseInt(el.value, 10) });
    }
    if (el.dataset.role === "sfont-program") {
      markSent(ctlKey("src", el.dataset.id, "", "sfont.program"));
      post("/api/channel/" + el.dataset.id + "/source-param",
        { name: "sfont.program", value: parseInt(el.value, 10) });
    }
    // Kit switch is live like program: a channel-9 program change through the
    // synth's event ring, so no rebuild/reload.
    if (el.dataset.role === "sfont-kit") {
      markSent(ctlKey("src", el.dataset.id, "", "sfont.kit"));
      post("/api/channel/" + el.dataset.id + "/source-param",
        { name: "sfont.kit", value: parseInt(el.value, 10) });
    }

    // Bank or song switch = structural change (new synthesizer / new parsed
    // file), so both rebuild the source and reload — the sfont-bank pattern.
    if (el.dataset.role === "midi-bank" || el.dataset.role === "midi-file") {
      var mId = el.dataset.id;
      var mBank = document.querySelector('select[data-role="midi-bank"][data-id="' + mId + '"]');
      var mFile = document.querySelector('select[data-role="midi-file"][data-id="' + mId + '"]');
      if (!mBank || !mBank.value || !mFile || !mFile.value) return;
      // Carry the row's toggles into the rebuild, as the sfont bank switch
      // does: a new song or bank shouldn't silently reset Loop or FX.
      var mLoop = document.querySelector('input[data-target="src"][data-id="' + mId + '"][data-param="midi.loop"]');
      var mFx = document.querySelector('input[data-target="src"][data-id="' + mId + '"][data-param="midi.fx"]');
      post("/api/channel/" + mId + "/source", {
        type: "midi",
        bank: mBank.value,
        path: mFile.value,
        loop: mLoop ? mLoop.checked : false,
        fxOff: mFx ? !mFx.checked : false,
      }).then(function (r) { if (r.ok) location.reload(); });
    }

    if (el.dataset.role === "group-select") {
      markSent(ctlKey("ch", el.dataset.id, "", "group"));
      post("/api/channel/" + el.dataset.id + "/group",
        { group: parseInt(el.value, 10) });
    }

    if (el.dataset.role === "mod-select" && el.value) {
      post("/api/channel/" + el.dataset.id + "/module/add", { name: el.value })
        .then(function (r) { if (r.ok) location.reload(); });
    }
  });

  function showSourceRows(id, type) {
    var osc = document.querySelector('.src-osc[data-id="' + id + '"]');
    var syn = document.querySelector('.src-synth[data-id="' + id + '"]');
    var sf = document.querySelector('.src-sfont[data-id="' + id + '"]');
    var mid = document.querySelector('.src-midi[data-id="' + id + '"]');
    var wav = document.querySelector('.src-wav[data-id="' + id + '"]');
    if (osc) osc.dataset.visible = type === "osc" ? "1" : "0";
    if (syn) syn.dataset.visible = type === "synth" ? "1" : "0";
    if (sf) sf.dataset.visible = type === "sfont" ? "1" : "0";
    if (mid) mid.dataset.visible = type === "midi" ? "1" : "0";
    if (wav) wav.dataset.visible = type === "wav" ? "1" : "0";
  }

  // Initialize source sub-row visibility from the current selects.
  document.querySelectorAll('select[data-role="source-select"]').forEach(function (sel) {
    showSourceRows(sel.dataset.id, sel.value);
  });

  // ---- virtual piano -------------------------------------------------------
  // Note events bypass debounced() on purpose: unlike a fader stream, every
  // key event matters and order must hold (a swallowed note-off is a stuck
  // note). They travel over the play socket (N-001, web/play.go): one open
  // WebSocket per tab, so each key is one small frame instead of an HTTP
  // round trip, and one ordered stream. Per-note POSTs remain the fallback
  // while the socket is connecting or reconnecting.

  // pianoRemote is set below when the page has a piano: the SSE "note"
  // handler calls it to light keys other tabs are playing (N-004).
  var pianoRemote = null;
  // paintDrumLabels is set below too; applyCtl calls it when a pushed
  // change flips a channel's drums mode (N-018).
  var paintDrumLabels = function () {};

  var pianoKeys = document.getElementById("piano-keys");
  if (pianoKeys) {
    var pianoSel = document.getElementById("piano-channel");
    var octLabel = document.getElementById("piano-oct");
    var base = 60; // MIDI note of the leftmost key; 60 = middle C (C4)
    var BASE_MIN = 24, BASE_MAX = 84; // C1..C6 (top key = base+24 = C8 max)

    var pianoCh = function () { return pianoSel ? pianoSel.value : "1"; };

    function light(note, on) {
      var idx = note - base;
      if (idx < 0 || idx > 24) return;
      var el = pianoKeys.querySelector('.piano-key[data-idx="' + idx + '"]');
      if (el) el.dataset.on = on ? "1" : "0";
    }

    // -- keys held in other tabs (N-004) --
    // Shown with data-remote, a separate attribute from this tab's own
    // data-on, so a remote note-off never unlights a key held here (and the
    // reverse). Lit whatever channel the other tab plays: the keyboard shows
    // what anyone is playing, which is the point for a teacher in one browser
    // and a student in another. Remote notes never reach the tutorial
    // checker; only this tab's noteOn/noteOff feed it.
    //
    // remoteHeld maps note -> {tabId: true}. Per-tab sets rather than a
    // count, so a retriggered note-on without an off between can't leave a
    // key lit forever.
    var remoteHeld = {};
    function paintRemote(note) {
      var idx = note - base;
      if (idx < 0 || idx > 24) return;
      var el = pianoKeys.querySelector('.piano-key[data-idx="' + idx + '"]');
      if (el) el.dataset.remote = remoteHeld[note] ? "1" : "0";
    }
    function repaintRemote() {
      pianoKeys.querySelectorAll('.piano-key[data-remote="1"]').forEach(function (k) {
        k.dataset.remote = "0";
      });
      Object.keys(remoteHeld).forEach(function (n) { paintRemote(parseInt(n, 10)); });
    }
    pianoRemote = {
      note: function (src, note, on) {
        var held = remoteHeld[note];
        if (on) {
          (remoteHeld[note] = held || {})[src] = true;
        } else if (held) {
          delete held[src];
          if (!Object.keys(held).length) delete remoteHeld[note];
        }
        paintRemote(note);
      },
      // Called when the event stream drops: note-offs sent meanwhile are
      // lost, so anything lit now could stay lit forever.
      clear: function () {
        remoteHeld = {};
        repaintRemote();
      },
    };

    // Every input route (mouse, computer keyboard, MIDI, tutorial demo)
    // funnels through these two calls, so the tutorial checker taps them here
    // rather than each producer separately.
    // sounding maps each held MIDI note to the channel it was started on.
    // A note-off must reach the synth that got the note-on: with the old
    // "whatever the selector says now" routing, switching the piano channel
    // while holding a chord sent the offs to the new channel and left the
    // old one ringing.
    var sounding = {};

    // -- play socket (N-001) --
    // Notes and the pedal go out over one WebSocket while it is open:
    //
    //   key event ─► playSend(msg) ─ socket open? ─ yes ─► ws.send (no reply
    //                                     │                unless refused)
    //                                     no
    //                                     ▼
    //                     POST /api/channel/N/note (the old path)
    //
    // The server reads the socket in one goroutine, so its messages arrive
    // in the order sent; the per-key chains below are only for POSTs. The
    // socket says which tab it is once ("hello"), since a browser can't set
    // X-Tab-Id on a WebSocket. It reconnects by itself with backoff; failing
    // that, every note still goes by POST, which toasts if the server is
    // really gone, so the socket itself never toasts. The server releases
    // whatever this tab was holding when the socket ends, which is what
    // keeps a tablet that drops off Wi-Fi mid-chord from leaving notes
    // ringing.
    var playWS = null, playRetryMs = 500;
    function connectPlay() {
      if (typeof WebSocket === "undefined") return;
      var ws;
      try {
        ws = new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/ws/play");
      } catch (_) { return; }
      playWS = ws;
      ws.onopen = function () {
        ws.send(JSON.stringify({ t: "hello", tab: tabId }));
        playRetryMs = 500;
      };
      // The only message the server sends: a refused note or pedal, with
      // the same text a refused POST's body would carry.
      ws.onmessage = function (e) {
        var m;
        try { m = JSON.parse(e.data); } catch (_) { return; }
        if (m && m.t === "err") {
          console.error("play socket:", m.msg);
          toast(String(m.msg || "Note refused").slice(0, 300), "error");
        }
      };
      ws.onclose = function () {
        if (playWS !== ws) return;
        playWS = null;
        setTimeout(connectPlay, playRetryMs);
        playRetryMs = Math.min(playRetryMs * 2, 5000);
      };
    }
    // playSend sends msg over the socket if it is open, and says whether it
    // did; the caller POSTs instead when it didn't.
    function playSend(msg) {
      if (!playWS || playWS.readyState !== 1) return false; // 1 = OPEN
      try { playWS.send(JSON.stringify(msg)); } catch (_) { return false; }
      return true;
    }
    connectPlay();

    // noteChains orders the POSTs for each channel+note pair. Every POST is
    // its own fetch, and the browser spreads them over parallel connections
    // the server handles concurrently, so a quick tap (drum pad, staccato)
    // could land its note-off *before* its note-on: the off is a no-op and
    // the on then sustains forever. Chaining per pair keeps that order
    // without serializing a chord's different notes behind each other.
    //
    // A key whose POST is still in flight keeps chaining even once the
    // socket is open: its next event waits for that POST's response (the
    // server has applied it by then) and then goes by socket. Sending
    // straight away could overtake it, the same race on a different road.
    var noteChains = {};
    function postNote(ch, body) {
      var key = ch + ":" + body.note;
      var msg = { t: "note", ch: parseInt(ch, 10), note: body.note, on: body.on, velocity: body.velocity || 0 };
      if (!noteChains[key] && playSend(msg)) return;
      var prev = noteChains[key] || Promise.resolve();
      var next = prev.then(function () {
        if (playSend(msg)) return null;
        return post("/api/channel/" + ch + "/note", body);
      });
      noteChains[key] = next;
      next.then(function () { if (noteChains[key] === next) delete noteChains[key]; });
    }

    function noteOn(note, vel) {
      var ch = pianoCh();
      sounding[note] = ch;
      light(note, true);
      postNote(ch, { note: note, on: true, velocity: vel });
      tutNoteOn(note);
    }
    function noteOff(note) {
      var ch = sounding[note] !== undefined ? sounding[note] : pianoCh();
      delete sounding[note];
      light(note, false);
      postNote(ch, { note: note, on: false });
      tutNoteOff(note);
    }

    // Sustain pedal (CC64). Client-side state gate: the space bar autorepeats
    // and MIDI pedals stream continuous values, but the server only needs the
    // down/up transitions. The release goes to the channel that got the
    // press, for the same reason note-offs do.
    var pedalDown = false, pedalCh = null;
    function pedalSet(down) {
      if (pedalDown === down) return;
      pedalDown = down;
      var ch = down ? pianoCh() : (pedalCh || pianoCh());
      pedalCh = down ? ch : null;
      if (playSend({ t: "pedal", ch: parseInt(ch, 10), down: down })) return;
      post("/api/channel/" + ch + "/pedal", { down: down });
    }

    // releaseAll lifts every key and the pedal. Called whenever the page can
    // no longer see the matching key-up: the window loses focus (Cmd-Tab
    // while holding "a" or Space: the keyup goes to another app), the tab is
    // hidden or unloaded, or the piano switches channels. Without it those
    // notes ring until the page reloads.
    function releaseAll() {
      Object.keys(sounding).forEach(function (n) { noteOff(parseInt(n, 10)); });
      kbdHeld = {};
      pointerNotes = {};
      pedalSet(false);
    }
    window.addEventListener("blur", releaseAll);
    window.addEventListener("pagehide", releaseAll);
    document.addEventListener("visibilitychange", function () {
      if (document.hidden) releaseAll();
    });

    // -- drum key labels (N-018) --
    // In drums mode every key is a different instrument, and the
    // note-name hints say nothing about which. When the piano's channel is a
    // SoundFont with Drums on, each key shows its percussion role from the
    // GM/GS map piano.go renders (Kick, Snare, HH Closed, ...). Read from the
    // strip's own controls, so it follows whatever the console shows: the
    // source select and the Drums key (including pushed changes).
    var drumNames = {};
    try { drumNames = JSON.parse(pianoKeys.dataset.drumNames || "{}"); } catch (_) {}
    function pianoDrumsOn() {
      var ch = pianoCh();
      var src = document.querySelector('select[data-role="source-select"][data-id="' + ch + '"]');
      var drums = document.querySelector('input[data-target="src"][data-id="' + ch + '"][data-param="sfont.drums"]');
      return !!(src && src.value === "sfont" && drums && drums.checked);
    }
    paintDrumLabels = function () {
      var on = pianoDrumsOn();
      pianoKeys.dataset.drums = on ? "1" : "0";
      pianoKeys.querySelectorAll(".piano-key").forEach(function (k) {
        var name = on ? (drumNames[base + parseInt(k.dataset.idx, 10)] || "") : "";
        var lbl = k.querySelector(".drum-label");
        if (!lbl) {
          if (!name) return;
          lbl = document.createElement("span");
          lbl.className = "drum-label";
          k.insertBefore(lbl, k.firstChild);
        }
        lbl.textContent = name;
      });
    };
    document.addEventListener("change", function (e) {
      var t = e.target;
      if (t && t.dataset && t.dataset.param === "sfont.drums") paintDrumLabels();
    });
    paintDrumLabels(); // a page rendered with a channel already in drums mode

    function setBase(nb) {
      base = Math.max(BASE_MIN, Math.min(BASE_MAX, nb));
      if (octLabel) octLabel.textContent = "C" + (base / 12 - 1);
      paintDrumLabels(); // the same key is a different drum an octave over
      // Clear highlights: lit keys now show different pitches. Held notes
      // still release correctly because note-offs use the stored pitch.
      pianoKeys.querySelectorAll('.piano-key[data-on="1"]').forEach(function (k) {
        k.dataset.on = "0";
      });
      // Remote keys are tracked by pitch, so they can be redrawn exactly.
      repaintRemote();
      // Re-aim tutorial guides: after a shift, the highlighted keys would
      // point at different pitches than the lesson expects.
      if (tutActive) guideStep();
    }

    // -- velocity curve --
    // piano.go renders the curve table as data-gamma / data-fixed on each
    // <option>; this block only evaluates the selected one. It is applied by
    // the two producers that actually measure touch (strike height, MIDI
    // velocity). Computer keys (0.8) and lesson playback (0.7) send constants
    // and bypass it: a curve over a constant would just be a hidden volume
    // knob that moves when the player changes their touch setting.
    var velSel = document.getElementById("vel-curve");

    // VEL_FLOOR is the softest real MIDI strike (1/127). Both synths read a
    // velocity <= 0 as "no pressure data" and substitute a solid 0.8, so a
    // hard curve that rounded a whisper to 0 would make the lightest touch
    // play loud — exactly backwards. Clamping here keeps every shaped strike
    // strictly positive.
    var VEL_FLOOR = 1 / 127;

    function shapeVel(v) {
      var o = velSel && velSel.options[velSel.selectedIndex];
      if (!o) return v;
      var out = o.dataset.fixed !== undefined
        ? parseFloat(o.dataset.fixed)
        : Math.pow(v, parseFloat(o.dataset.gamma || "1"));
      return Math.min(1, Math.max(VEL_FLOOR, out));
    }

    if (velSel) {
      // Restore the per-browser choice (same convention as "midi-in"). An
      // unknown key (a curve renamed or removed since it was saved) leaves
      // selectedIndex at -1, so fall back to the first option, which
      // piano.go guarantees is linear.
      try {
        var savedCurve = localStorage.getItem("vel-curve");
        if (savedCurve) {
          velSel.value = savedCurve;
          if (velSel.selectedIndex < 0) velSel.selectedIndex = 0;
        }
      } catch (_) {}
      velSel.addEventListener("change", function () {
        try { localStorage.setItem("vel-curve", velSel.value); } catch (_) {}
      });
    }

    // -- mouse / touch: press, release, and glissando (drag across keys) --

    var pointerNotes = {}; // pointerId -> sounding MIDI note

    function velFromEvent(e, el) {
      // Strike position as velocity: clicking low on the key plays louder,
      // mirroring how far a real key travels. The raw 0.35..1 span is then
      // run through the player's velocity curve like MIDI input is.
      var r = el.getBoundingClientRect();
      var y = (e.clientY - r.top) / r.height;
      return shapeVel(Math.min(1, Math.max(0.2, 0.35 + 0.65 * y)));
    }

    pianoKeys.addEventListener("pointerdown", function (e) {
      var el = e.target.closest(".piano-key");
      if (!el) return;
      e.preventDefault();
      var note = base + parseInt(el.dataset.idx, 10);
      pointerNotes[e.pointerId] = note;
      noteOn(note, velFromEvent(e, el));
    });

    pianoKeys.addEventListener("pointerover", function (e) {
      if (pointerNotes[e.pointerId] === undefined || !(e.buttons & 1)) return;
      var el = e.target.closest(".piano-key");
      if (!el) return;
      var note = base + parseInt(el.dataset.idx, 10);
      if (note === pointerNotes[e.pointerId]) return;
      noteOff(pointerNotes[e.pointerId]);
      pointerNotes[e.pointerId] = note;
      noteOn(note, velFromEvent(e, el));
    });

    function releasePointer(e) {
      if (pointerNotes[e.pointerId] === undefined) return;
      noteOff(pointerNotes[e.pointerId]);
      delete pointerNotes[e.pointerId];
    }
    document.addEventListener("pointerup", releasePointer);
    document.addEventListener("pointercancel", releasePointer);

    // -- computer keyboard: home row whites, row above blacks --

    var KEYMAP = {
      a: 0, w: 1, s: 2, e: 3, d: 4, f: 5, t: 6, g: 7, y: 8, h: 9, u: 10, j: 11,
      k: 12, o: 13, l: 14, p: 15, ";": 16,
    };
    var kbdHeld = {}; // key char -> sounding MIDI note (pitch fixed at press
                      // time, so an octave shift mid-hold can't strand a note)

    // isTypingTarget: does this keystroke belong to a field the user is
    // typing into? Only text-entry controls qualify. It used to match every
    // <input>, and a fader or slider keeps focus after it is dragged, so one
    // touch of any slider silently disabled the computer-keyboard piano and
    // the Space pedal until the user clicked somewhere else. Sliders,
    // checkboxes and buttons take no letters, so the piano keeps them.
    var TEXT_INPUT_TYPES = { text: 1, search: 1, email: 1, url: 1, tel: 1, password: 1, number: 1 };
    function isTypingTarget(e) {
      var t = e.target;
      if (!t) return false;
      if (t.isContentEditable || t.tagName === "TEXTAREA" || t.tagName === "SELECT") return true;
      if (t.tagName === "INPUT") return !!TEXT_INPUT_TYPES[(t.type || "text").toLowerCase()];
      return false;
    }

    // spaceActivates: is focus on a control that Space presses? Space is the
    // keyboard's activate key for buttons, checkboxes and <summary>; taking
    // it for the pedal there left keyboard users unable to press MUTE, REC
    // or a section's on key (N-044). Letters still play the piano from those
    // controls, and Space still pedals from sliders, the page, and keys.
    var SPACE_INPUT_TYPES = { checkbox: 1, radio: 1, button: 1, submit: 1, reset: 1 };
    function spaceActivates(t) {
      if (!t || !t.tagName) return false;
      if (t.tagName === "BUTTON" || t.tagName === "SUMMARY") return true;
      if (t.tagName === "INPUT") return !!SPACE_INPUT_TYPES[(t.type || "").toLowerCase()];
      return t.getAttribute && t.getAttribute("role") === "button";
    }

    document.addEventListener("keydown", function (e) {
      if (e.repeat || e.metaKey || e.ctrlKey || e.altKey || isTypingTarget(e)) return;
      var k = e.key.toLowerCase();
      if (k === " ") {
        if (spaceActivates(e.target)) return; // let Space press the control
        // preventDefault stops page scroll.
        e.preventDefault();
        return pedalSet(true);
      }
      if (k === "z") return setBase(base - 12);
      if (k === "x") return setBase(base + 12);
      if (!(k in KEYMAP) || kbdHeld[k] !== undefined) return;
      var note = base + KEYMAP[k];
      kbdHeld[k] = note;
      noteOn(note, 0.8);
    });

    document.addEventListener("keyup", function (e) {
      var k = e.key.toLowerCase();
      if (k === " ") return pedalSet(false);
      if (kbdHeld[k] === undefined) return;
      noteOff(kbdHeld[k]);
      delete kbdHeld[k];
    });

    document.getElementById("piano-oct-down").addEventListener("click", function () {
      setBase(base - 12);
    });
    document.getElementById("piano-oct-up").addEventListener("click", function () {
      setBase(base + 12);
    });

    // Picking a channel that isn't running a synth installs one (structural
    // change → reload, per the page's single-source-of-truth convention).
    if (pianoSel) pianoSel.addEventListener("change", function () {
      // Lift everything first: held notes and the pedal belong to the
      // previous channel (releaseAll routes each off to its own channel).
      releaseAll();
      paintDrumLabels(); // the new channel may or may not be in drums mode
      var opt = pianoSel.options[pianoSel.selectedIndex];
      if (opt && opt.dataset.synth === "1") return;
      post("/api/channel/" + pianoSel.value + "/source", { type: "synth" }).then(function (r) {
        if (r.ok) location.reload();
      });
    });

    // -- Web MIDI: a hardware keyboard is just another producer of the same
    // noteOn/noteOff calls the on-screen keys make, so the velocity curve, key
    // lighting, and channel routing are all shared. Notes deliberately skip
    // debounced() for the same reason on-screen notes do. --

    var midiBox = document.getElementById("midi-box");
    var midiDot = document.getElementById("midi-dot");
    var midiSel = document.getElementById("midi-in");

    if (!navigator.requestMIDIAccess) {
      // No Web MIDI (e.g. Safari): hide the shell rather than show a dead
      // control. The rest of the piano works as before.
      if (midiBox) midiBox.style.display = "none";
    } else if (midiSel) {
      var midiInput = null; // the MIDIInput currently feeding the synth
      var midiHeld = {};    // note -> true; lets rebind/unplug release notes

      // Release everything this device is sounding. Called before any
      // rebind or on device loss — otherwise a note held across an unplug
      // would ring until voice-steal claimed it (or forever, pre-decay).
      function midiPanic() {
        Object.keys(midiHeld).forEach(function (n) { noteOff(parseInt(n, 10)); });
        midiHeld = {};
        pedalSet(false); // an unplugged pedal can never send its own release
      }

      function onMIDIMessage(e) {
        var status = e.data[0] & 0xf0, note = e.data[1], vel = e.data[2];
        // Listen omni (low nibble = MIDI channel, ignored): a single-synth
        // target has no use for channel filtering yet. Many keyboards send
        // note-on velocity 0 instead of a real note-off (running-status
        // optimization), so both spellings must release the note.
        if (status === 0x90 && vel > 0) {
          midiHeld[note] = true;
          noteOn(note, shapeVel(vel / 127));
        } else if (status === 0x80 || (status === 0x90 && vel === 0)) {
          if (midiHeld[note]) {
            delete midiHeld[note];
            noteOff(note);
          }
        } else if (status === 0xb0 && note === 64) {
          // CC64 sustain: hardware sends a continuous 0..127; ≥64 is the
          // MIDI-standard "down" threshold. pedalSet dedupes the stream.
          pedalSet(vel >= 64);
        } else if (status === 0xc0) {
          // Program change (two-byte message: data[1] is the program).
          programChange(note);
        }
      }

      // programChange routes a keyboard's program buttons (N-019) to the
      // select that owns "program" on the piano's channel: the kit select
      // for a SoundFont in drums mode, the instrument select for a
      // SoundFont otherwise, the preset select for the additive synth. It
      // sets the select and fires its change event, so the existing
      // handler posts it, marks it sent, and other tabs get the push: one
      // path for a click and a button press.
      //
      // Only programs the select offers are taken: a kit the bank lacks, or
      // a program past the synth's eight presets, is ignored rather than
      // sent as a number the server or the list can't show.
      function programChange(prog) {
        var ch = pianoCh();
        var src = document.querySelector('select[data-role="source-select"][data-id="' + ch + '"]');
        var role = null;
        if (src && src.value === "sfont") {
          var drums = document.querySelector('input[data-target="src"][data-id="' + ch + '"][data-param="sfont.drums"]');
          role = drums && drums.checked ? "sfont-kit" : "sfont-program";
        } else if (src && src.value === "synth") {
          role = "synth-preset";
        }
        if (!role) return;
        var sel = document.querySelector('select[data-role="' + role + '"][data-id="' + ch + '"]');
        var v = String(prog);
        if (!sel || sel.value === v) return;
        if (!Array.prototype.some.call(sel.options, function (o) { return o.value === v; })) return;
        sel.value = v;
        sel.dispatchEvent(new Event("change", { bubbles: true }));
      }

      function bindInput(access, id) {
        midiPanic();
        if (midiInput) midiInput.onmidimessage = null;
        midiInput = id ? access.inputs.get(id) || null : null;
        if (midiInput) midiInput.onmidimessage = onMIDIMessage;
        midiDot.dataset.live = midiInput ? "1" : "0";
        midiDot.title = midiInput ? "MIDI: " + midiInput.name : "MIDI: no device";
        try { localStorage.setItem("midi-in", id || ""); } catch (_) {}
      }

      // Rebuild the device list. Selection preference: what's currently
      // bound, then the remembered device, then the first available — so
      // plugging in a keyboard just works on a fresh profile.
      function refreshInputs(access) {
        var want = (midiInput && midiInput.id) || (function () {
          try { return localStorage.getItem("midi-in") || ""; } catch (_) { return ""; }
        })();
        midiSel.innerHTML = "";
        var none = document.createElement("option");
        none.value = "";
        none.textContent = "MIDI: none";
        midiSel.appendChild(none);
        access.inputs.forEach(function (inp) {
          var o = document.createElement("option");
          o.value = inp.id;
          o.textContent = inp.name || inp.id;
          midiSel.appendChild(o);
        });
        if (want && access.inputs.get(want)) midiSel.value = want;
        else if (access.inputs.size > 0) midiSel.value = access.inputs.keys().next().value;
        bindInput(access, midiSel.value);
      }

      navigator.requestMIDIAccess().then(function (access) {
        refreshInputs(access);
        // statechange covers hot-plug both ways; a full refresh (rather than
        // incremental patching) keeps the list and binding trivially
        // consistent, and midiPanic() inside bindInput prevents stuck notes
        // when the bound device is the one that vanished.
        access.onstatechange = function () { refreshInputs(access); };
        midiSel.addEventListener("change", function () { bindInput(access, midiSel.value); });
      }, function () {
        // Permission denied: keep the shell visible but inert so the user
        // can see why a plugged-in keyboard is silent.
        midiDot.dataset.live = "err";
        midiDot.title = "MIDI access blocked by the browser";
        midiSel.disabled = true;
        midiSel.options[0].textContent = "MIDI blocked";
      });
    }

    // -- tutorial: guided lessons over the same noteOn/noteOff plumbing --
    // The server owns the lesson catalog (/api/lessons); this block owns all
    // interaction. Amber guide rings mark the next step's keys, any input
    // route can answer (they all funnel through noteOn), chord steps advance
    // only when the full set is held at once, and Listen replays the lesson
    // through the synth by driving the very same noteOn/noteOff as live play.

    var tutPanel = document.getElementById("tutorial");
    var tutSel = document.getElementById("tut-lesson");
    var tutStrip = document.getElementById("tut-strip");
    var tutProg = document.getElementById("tut-progress");
    var tutStats = document.getElementById("tut-stats");
    var tutMsg = document.getElementById("tut-msg");

    var tutLessons = [];   // catalog fetched once at page load
    var tutProgress = {};  // lesson name -> {completions, bestMisses, lastMisses};
                           // seeded from /api/tutorial/progress, updated locally on
                           // each pass so the UI never waits on a round-trip
    var tutActive = false; // when true, tutNoteOn checks input against steps
    var tutStep = 0, tutMisses = 0;
    var tutHeld = {};      // note -> true; lets chord steps require a full hold
    var demoOn = false;    // demo notes replay through noteOn; this flag keeps
                           // them (and stray play during a demo) out of the checker
    // demoSched is the pending count-in and/or demo (a beatSchedule), so Stop
    // can cancel both at once; it replaced an array of timer ids
    // (demoTimers) when the schedule began re-aiming its own timer (N-060).
    var demoSched = null, demoSounding = {};

    function tutLesson() {
      return tutSel ? tutLessons[parseInt(tutSel.value, 10)] || null : null;
    }

    // Input checker, fed by noteOn. A note outside the current step counts as
    // a miss (red flash); a step completes when every one of its notes is
    // down simultaneously — which for melody steps is just the one note.
    // Checking only on note-on means holding a common tone across two chords
    // is fine, exactly as it is on a real piano.
    function tutNoteOn(note) {
      if (!tutActive || demoOn) return;
      tutHeld[note] = true;
      var lesson = tutLesson();
      var step = lesson && lesson.steps[tutStep];
      if (!step) return;
      if (step.notes.indexOf(note) === -1) {
        tutMisses++;
        flashMiss(note);
        paintTutProgress();
        return;
      }
      var complete = step.notes.every(function (n) { return tutHeld[n]; });
      if (complete) tutAdvance();
    }

    function tutNoteOff(note) { delete tutHeld[note]; }

    function keyEl(note) {
      var idx = note - base;
      if (idx < 0 || idx > 24) return null;
      return pianoKeys.querySelector('.piano-key[data-idx="' + idx + '"]');
    }

    function clearGuides() {
      pianoKeys.querySelectorAll('.piano-key[data-guide="1"]').forEach(function (k) {
        k.removeAttribute("data-guide");
      });
    }

    function guideStep() {
      clearGuides();
      var lesson = tutLesson();
      var step = tutActive && lesson && lesson.steps[tutStep];
      if (!step) return;
      step.notes.forEach(function (n) {
        var el = keyEl(n);
        if (el) el.dataset.guide = "1";
      });
    }

    function flashMiss(note) {
      var el = keyEl(note);
      if (!el) return;
      el.dataset.miss = "1";
      setTimeout(function () { el.removeAttribute("data-miss"); }, 250);
    }

    function buildStrip(lesson) {
      tutStrip.innerHTML = "";
      lesson.steps.forEach(function (s, i) {
        var chip = document.createElement("span");
        chip.className = "tut-chip";
        chip.dataset.i = String(i);
        chip.textContent = s.label;
        tutStrip.appendChild(chip);
      });
    }

    // Mark chips before cur done, cur current, the rest pending; cur = -1
    // clears everything. Steps.length marks the whole strip done.
    function stripCursor(cur) {
      tutStrip.querySelectorAll(".tut-chip").forEach(function (chip) {
        var i = parseInt(chip.dataset.i, 10);
        if (i < cur) {
          chip.dataset.done = "1";
          chip.removeAttribute("data-cur");
        } else if (i === cur) {
          chip.dataset.cur = "1";
          chip.removeAttribute("data-done");
          chip.scrollIntoView({ block: "nearest", inline: "center" });
        } else {
          chip.removeAttribute("data-done");
          chip.removeAttribute("data-cur");
        }
      });
    }

    function paintTutProgress() {
      var lesson = tutLesson();
      if (!lesson) { tutProg.textContent = ""; return; }
      var text = Math.min(tutStep + 1, lesson.steps.length) + "/" + lesson.steps.length;
      if (tutMisses) text += " · " + tutMisses + " missed";
      tutProg.textContent = text;
      // Pace against the record (N-022): amber once this run has more
      // misses than the best, i.e. can't beat it any more.
      var rec = tutProgress[lesson.name];
      tutProg.dataset.pace = rec && rec.completions && tutMisses > rec.bestMisses ? "over" : "ok";
    }

    // missText reads a miss count the way the lesson messages do.
    function missText(n) { return n === 0 ? "flawless" : n + " missed"; }

    // paintTutStats shows the lesson's record beside the progress window
    // while it runs (N-022): "best: flawless · last: 2 missed · 3×". The
    // one-line progressNote only appeared in the idle preview, so the
    // number to beat vanished the moment the lesson started.
    function paintTutStats(lesson) {
      var rec = lesson && tutProgress[lesson.name];
      tutStats.removeAttribute("data-verdict");
      if (!rec || !rec.completions) { tutStats.textContent = ""; return; }
      tutStats.textContent = "best: " + missText(rec.bestMisses) +
        " · last: " + missText(rec.lastMisses) + " · " + rec.completions + "×";
    }

    // verdictText compares a finished run with the best before it, for the
    // stats line at the end of a run (N-022).
    function verdictText(prev, misses) {
      if (!prev || !prev.completions) return "first pass";
      if (misses < prev.bestMisses) return "new best (was " + missText(prev.bestMisses) + ")";
      if (misses === prev.bestMisses) return "matched your best";
      return "best still " + missText(prev.bestMisses) + " · last time " + missText(prev.lastMisses);
    }

    // Shift the keyboard so every lesson note is visible: base goes to the C
    // at or below the lesson's lowest note (lessons are authored to span at
    // most the two visible octaves from there).
    function fitBase(lesson) {
      var min = Infinity;
      lesson.steps.forEach(function (s) {
        s.notes.forEach(function (n) { min = Math.min(min, n); });
      });
      if (isFinite(min)) setBase(Math.floor(min / 12) * 12);
    }

    // Count-in: n clicks before a lesson arms or a demo plays, so the pace is
    // in the player's ear before the first note. The first beat is accented,
    // matching the metronome's bar-start voicing. The count-in is demoSched,
    // which the demo then carries on, so Stop (or switching lessons) cancels
    // a pending count-in exactly the way it silences a demo.
    //
    // Pace comes from the metronome's BPM input (metroIntervalMs, the same
    // clock the record count-in uses; while the metronome runs, the engine's
    // own tempo from the meter frames) rather than the lesson data: the tempo
    // the player set is the tempo they expect to be counted in at, and one
    // knob now governs every count-in on the page. The interval is read here
    // rather than passed in because both call sites would pass the same
    // expression. Previous scheme, kept for reference — lesson-derived pace:
    //   var ms = (lesson.steps[0] && lesson.steps[0].ms) || 400;
    //   return Math.max(300, Math.min(700, ms));
    //
    // The toggle is read here (not at the call sites) so both Start and
    // Listen honor it through one gate; when off, done() runs synchronously —
    // the lesson arms on the same click, nothing pending to cancel.
    // Splitting the gate (Listen always counting in, only Start obeying the
    // box) was considered and declined (N-023): the box's tooltip promises
    // "a lesson or demo", and clicks before a demo after unchecking it would
    // read as the setting not taking. (A third reason then — Listen's
    // count-in ran at the metronome tempo while the demo played fixed
    // millisecond steps — went away with N-058: steps are now in beats.)
    //
    // done receives the count-in's schedule and the beat it starts on, on
    // both paths, and the Listen demo keeps scheduling on that same clock,
    // so it plays at exactly the pace the clicks set. Metronome off: the
    // clock is the BPM input's tempo read at the press, so a BPM edit made
    // during the count-in doesn't change the demo (N-058's rule; reading
    // metroIntervalMs() again inside done would). Metronome running: the
    // clock follows the engine, so a BPM edit changes the clicks and the
    // demo together (N-060). Start ignores the arguments: the player sets
    // their own pace.
    //
    // Length is one bar of the metronome's meter (#metro-beats), as the
    // record count-in already counts: 3/4 counts "3 2 1", 6/8 six clicks.
    // It was a fixed four before, which in 3/4 started the lesson a beat
    // into the second bar. Read at call time, like the tempo, so a meter
    // change applies to the next Start/Listen without a reload.
    //
    // While the metronome runs, the count-in ends on its next bar line, ½ to
    // 1½ bars away, on the engine's grid from the meter frames (startCountIn,
    // shared with REC; N-059), re-aimed on every frame (N-060). The demo then
    // starts on a downbeat and its steps, whole beats long, land on the
    // clicks, through tempo edits and tap re-phases too. Before, it ran a bar
    // of timers from the press and the demo's notes fell at an arbitrary
    // offset from the engine's clicks. The schedule itself (clicks only
    // while the metronome is off, the countdown text) is startCountIn's.
    // Previous scheme, kept for reference:
    //   for (i = 0; i < n; i++) setTimeout(click+text, i * intervalMs);
    //   setTimeout(done(intervalMs), n * intervalMs);
    //
    // With the box unchecked the start stays immediate even while the
    // metronome runs: the box promises "start on the spot", so it does not
    // wait for a bar line. The demo then follows the click's tempo but not
    // its phase (scheduleNow).
    var tutCountBox = document.getElementById("tut-countin");

    function countIn(done) {
      if (tutCountBox && !tutCountBox.checked) {
        demoSched = scheduleNow(done);
        return;
      }
      demoSched = startCountIn(function (left) {
        tutMsg.textContent = "Count-in… " + left;
      }, done);
    }

    // -- lesson takes (N-013) --
    // With Rec checked, a pass is recorded from the moment the lesson arms
    // (after the count-in, so the clicks' bar isn't in the take; the click
    // never reaches a take anyway) until a tail after the last step. The
    // server records the mix through the REC recorder and the notes into a
    // .mid (web/lessontake.go); this tab only says start and stop.
    //
    // takeChain orders the two posts. They are separate fetches, which the
    // browser may send on parallel connections, so without the chain a
    // quick Stop → Start (Count-in off) could land the new take's start
    // before the old one's stop and be refused as "already recording". The
    // chain resolves to the running take's id, or null when the start was
    // refused or failed, so a stop for a take that never started sends
    // nothing. takeLive says a take was asked for and not yet stopped, so
    // repeated stops (Stop, then another lesson) post once.
    //
    //   takeStart ─► chain: POST take/start ─► id | null
    //   takeStop  ─► chain: (id) ─► POST take/stop {id} ─► toast
    var tutRecBox = document.getElementById("tut-rec");
    var takeChain = Promise.resolve(null), takeLive = false, takeTail = null;

    function takeStart(lesson) {
      if (!tutRecBox || !tutRecBox.checked) return;
      var body = { lesson: lesson.name, ch: parseInt(pianoCh(), 10) };
      takeLive = true;
      takeChain = takeChain.then(function () {
        // quiet: a refusal gets its own wording below rather than the raw
        // server text as an error toast. The lesson plays on either way.
        return post("/api/tutorial/take/start", body, { quiet: true }).then(function (r) {
          if (r.ok) return r.json().then(function (d) { return (d && d.id) || null; });
          return r.text().then(function (t) {
            // 409: REC (or a pass in another tab) already holds the one
            // recorder. The server's text says the pass is in that take,
            // which is true, so it is shown as is rather than as a failure.
            // Server errors are lowercase phrases; this one is shown as a
            // sentence of its own, so it gets a capital.
            var msg = r.status === 409 && t
              ? t.charAt(0).toUpperCase() + t.slice(1)
              : "This pass isn't being recorded: " + (t || "the server is unreachable");
            toast(msg.slice(0, 300), "warn");
            return null;
          });
        });
      });
    }

    // takeStop ends the take now: Stop, another lesson, Start or Listen
    // again, unchecking Rec, or the tail after the last step running out.
    // A take REC already ended answers stopped:false and shows nothing
    // here; REC's own toast reported it.
    function takeStop() {
      if (takeTail) { clearTimeout(takeTail); takeTail = null; }
      if (!takeLive) return;
      takeLive = false;
      takeChain = takeChain.then(function (id) {
        if (!id) return null;
        return post("/api/tutorial/take/stop", { id: id }).then(function (r) {
          if (!r.ok) return null;
          return r.json().then(function (d) {
            if (d && d.discarded) toast("Nothing was played, so the take was discarded", "ok");
            else reportTake(d);
            return null;
          });
        });
      });
    }

    // takeFinish runs when the last step completes. That is the moment its
    // keys go down, so the take runs on for the step's own length plus a
    // second and a bit for the release and any reverb to ring out. The
    // length is read at the metronome's beat now, the pace the player was
    // counted in at.
    function takeFinish(lesson) {
      if (!takeLive) return;
      var lastStep = lesson.steps[lesson.steps.length - 1];
      var tailMs = ((lastStep && lastStep.beats) || 1) * metroIntervalMs() + 1200;
      takeTail = setTimeout(takeStop, tailMs);
    }

    function startLesson() {
      var lesson = tutLesson();
      if (!lesson) return;
      stopDemo();
      takeStop(); // a restart ends the previous pass's take (or its tail)
      tutActive = false; // arms only after the count-in completes
      clearGuides();
      fitBase(lesson);
      buildStrip(lesson);
      stripCursor(-1);
      countIn(function () {
        takeStart(lesson); // first, so the take is running before the first key
        tutActive = true;
        tutStep = 0;
        tutMisses = 0;
        tutHeld = {};
        stripCursor(0);
        guideStep();
        paintTutProgress();
        paintTutStats(lesson);
        tutMsg.textContent = lesson.steps[0].notes.length > 1
          ? "Hold every ringed key at once"
          : "Play the ringed key";
      });
    }

    function tutAdvance() {
      var lesson = tutLesson();
      tutStep++;
      if (tutStep >= lesson.steps.length) {
        tutActive = false;
        clearGuides();
        stripCursor(lesson.steps.length);
        paintTutProgress();
        tutMsg.textContent = tutMisses === 0
          ? "Lesson complete — flawless!"
          : "Lesson complete — " + tutMisses + " missed. Try again?";
        takeFinish(lesson);
        // Persist the pass and mirror it locally so the ✓ and the stats
        // line update immediately; the POST is fire-and-forget because the
        // server recomputes best/completions from its own row anyway.
        post("/api/tutorial/pass", { lesson: lesson.name, misses: tutMisses });
        var prev = tutProgress[lesson.name];
        var verdict = verdictText(prev && { completions: prev.completions, bestMisses: prev.bestMisses, lastMisses: prev.lastMisses }, tutMisses);
        var rec = tutProgress[lesson.name] || { completions: 0, bestMisses: tutMisses };
        rec.completions++;
        rec.bestMisses = Math.min(rec.bestMisses, tutMisses);
        rec.lastMisses = tutMisses;
        tutProgress[lesson.name] = rec;
        markLessonOptions();
        tutStats.textContent = verdict;
        if (verdict.indexOf("new best") === 0 || verdict === "first pass") tutStats.dataset.verdict = "best";
        else tutStats.removeAttribute("data-verdict");
        return;
      }
      stripCursor(tutStep);
      guideStep();
      paintTutProgress();
    }

    // Decorate the lesson picker with a ✓ on every completed lesson. Option
    // values are catalog indexes, so each option resolves to its lesson and
    // the checkmark rides the option text — no extra markup needed.
    function markLessonOptions() {
      Array.prototype.forEach.call(tutSel.options, function (opt) {
        var lesson = tutLessons[parseInt(opt.value, 10)];
        if (!lesson) return;
        var rec = tutProgress[lesson.name];
        opt.textContent = lesson.name + (rec && rec.completions ? " ✓" : "");
      });
    }


    function stopDemo() {
      if (demoSched) demoSched.cancel();
      demoSched = null;
      demoOn = false;
      Object.keys(demoSounding).forEach(function (n) { noteOff(parseInt(n, 10)); });
      demoSounding = {};
    }

    // Listen mode: schedule the whole lesson up front, on the count-in's
    // schedule. Timing is display-grade, not sequencer-grade — fine for
    // "hear how it goes". Notes release slightly early so repeats re-strike
    // audibly.
    //
    // Step lengths are in beats (N-058). Each step is an event at its beat
    // position from the count-in's start beat, so the demo keeps the pace
    // the clicks set and, while the metronome runs, stays on its beats as
    // frames re-aim the schedule (N-060). Previous schemes, kept for
    // reference — fixed lesson milliseconds, independent of the metronome:
    //   var dur = s.ms || 400;
    // and then (N-058/N-059) milliseconds at the count-in's beat interval:
    //   var dur = (s.beats || 1) * beatMs;  setTimeout(on, t); t += dur;
    //
    // The early release is 80 ms, capped at half the step: at 300 BPM a
    // beat is 200 ms, and a future half-beat step (100 ms) would otherwise
    // sound for only 20 ms. It is an ms offset from the next step's beat,
    // worked out at the beat length when the demo starts; a later tempo
    // change moves the beat but keeps the 80 ms.
    function playDemo() {
      var lesson = tutLesson();
      if (!lesson) return;
      stopDemo();
      takeStop(); // the demo is not the player's pass
      tutActive = false; // Listen is its own mode; Start re-arms checking
      clearGuides();
      fitBase(lesson);
      buildStrip(lesson);
      demoOn = true; // spans the count-in too, keeping stray play out of the checker
      countIn(function (sched, start) {
        tutMsg.textContent = "Listen…";
        var beat = start;
        lesson.steps.forEach(function (s, i) {
          var len = s.beats || 1;
          var release = Math.min(80, len * sched.clock.beatMs / 2);
          sched.at(beat, 0, function () {
            stripCursor(i);
            s.notes.forEach(function (n) { demoSounding[n] = true; noteOn(n, 0.7); });
          });
          sched.at(beat + len, -release, function () {
            s.notes.forEach(function (n) { delete demoSounding[n]; noteOff(n); });
          });
          beat += len;
        });
        sched.at(beat, 0, function () {
          demoOn = false;
          stripCursor(-1);
          tutMsg.textContent = lesson.desc + " Press Start to try it.";
        });
      });
    }

    function stopTutorial() {
      tutActive = false;
      stopDemo();
      takeStop(); // keeps a partial pass (deleted server-side if nothing was played)
      clearGuides();
      previewLesson();
    }

    // Idle view of the selected lesson: its chips and description, no cursor.
    function previewLesson() {
      var lesson = tutLesson();
      if (!lesson) return;
      buildStrip(lesson);
      // The lifetime record used to ride this message as a suffix
      // (progressNote: "Completed 3× · best: flawless."); paintTutStats now
      // shows it, with the last run too, in one place idle or playing.
      tutMsg.textContent = lesson.desc;
      tutProg.textContent = "";
      tutProg.dataset.pace = "ok";
      // The record stays on screen at idle too, in the same place it sits
      // while playing, so it doesn't jump between the message and the strip.
      paintTutStats(lesson);
    }

    if (tutPanel && tutSel) {
      // Catalog and progress load as independent fetches; each one calls
      // markLessonOptions + previewLesson, so whichever lands second paints
      // the complete picture and arrival order never matters.
      fetch("/api/lessons").then(function (r) { return r.json(); }).then(function (d) {
        tutLessons = d || [];
        markLessonOptions();
        previewLesson();
      }).catch(function (e) { console.error("lessons", e); });

      fetch("/api/tutorial/progress").then(function (r) { return r.json(); }).then(function (d) {
        (d || []).forEach(function (p) { tutProgress[p.lesson] = p; });
        markLessonOptions();
        previewLesson();
      }).catch(function (e) { console.error("tutorial progress", e); });

      tutSel.addEventListener("change", function () {
        tutActive = false;
        stopDemo();
        takeStop();
        clearGuides();
        previewLesson();
      });
      // Persist the count-in preference the moment it's toggled. No debounce
      // (checkboxes fire one change per click) and no reload — the server
      // renders it back on the next page load, metronome-settings style.
      if (tutCountBox) tutCountBox.addEventListener("change", function () {
        post("/api/setting", { key: "tut.countin", value: tutCountBox.checked ? "1" : "0" });
      });
      // Rec persists the same way. Unchecking it mid-pass also ends the
      // pass's take there: "stop recording" is what the press means.
      if (tutRecBox) tutRecBox.addEventListener("change", function () {
        post("/api/setting", { key: "tut.rec", value: tutRecBox.checked ? "1" : "0" });
        if (!tutRecBox.checked) takeStop();
      });
      document.getElementById("tut-start").addEventListener("click", startLesson);
      document.getElementById("tut-demo").addEventListener("click", playDemo);
      document.getElementById("tut-stop").addEventListener("click", stopTutorial);
    }
  }

  // ---- metronome -----------------------------------------------------------
  // The engine keeps the beat clock (N-021): the audio callback counts
  // samples per beat and starts each click on its exact frame, so spacing is
  // sample-accurate whatever the browser, network or OS scheduler is doing,
  // and clicks never land in recordings. This tab only starts, stops and
  // retunes it, posting only what changed to /api/metronome:
  //
  //   CLICK {on} · BPM {bpm} · meter {beats} · tap {bpm, rephase} ──► engine clock
  //   CLICK flash + lit ◄── meter frame {beat, pos, per, next ms} every ~80 ms
  //   other tabs        ◄── "ctl" push {t:"metro", p:"on"|"bpm"|"beats"}
  //
  // There is one metronome for the console, not one per tab, so it keeps
  // running across a reload and every tab shows the same state.

  var metroBtn = document.getElementById("metro-btn");
  var metroBpm = document.getElementById("metro-bpm");
  var metroBeats = document.getElementById("metro-beats");
  // Rendered lit when the engine's metronome was already running.
  var metroOn = !!(metroBtn && metroBtn.dataset.on === "1");

  // metroBpmValue is the input's tempo, clamped to the engine's 30–300, or
  // 120 while the input holds nothing usable (mid-edit).
  function metroBpmValue() {
    var bpm = parseFloat(metroBpm.value);
    if (!isFinite(bpm)) bpm = 120;
    return Math.max(30, Math.min(300, bpm));
  }

  // metroIntervalMs is one beat at the input's tempo. With the metronome off,
  // the count-ins (record and tutorial) pace themselves with browser timers
  // at this rate. While it runs they follow the engine's own tempo from the
  // meter frames instead (newBeatClock).
  function metroIntervalMs() {
    return 60000 / metroBpmValue();
  }

  // metroBeatsPerBar is the meter's beat count (2, 3, 4 or 6), the length of
  // every count-in on the page (record and tutorial). Falls back to 4 if the
  // select is ever missing or holds a non-number.
  function metroBeatsPerBar() {
    return (metroBeats && parseInt(metroBeats.value, 10)) || 4;
  }

  // sendMetro posts a change: only the fields given (on, bpm, beats,
  // rephase), so two changes in flight together can't undo each other on
  // the server, and a tab that missed another tab's change can't send its
  // stale copy back. The fields sent are marked as sent: the server pushes
  // them back to every tab, this one included, and this tab already shows
  // them.
  function sendMetro(change) {
    ["on", "bpm", "beats"].forEach(function (p) {
      if (p in change) markSent(ctlKey("metro", "0", "", p));
    });
    return post("/api/metronome", change);
  }

  // metroHoldUntil keeps meter frames from repainting the CLICK key just
  // after a local toggle: a frame built before the post landed still shows
  // the old state, and would flick the key back for a frame.
  var metroHoldUntil = 0;

  // metroSet turns the metronome on or off. Optimistic, so the key answers
  // at once; rolled back if the server refuses. Turning it on always starts
  // a fresh bar on the accent (the engine restarts its count).
  function metroSet(on) {
    metroOn = on;
    setPressed(metroBtn, on);
    metroHoldUntil = Date.now() + 500;
    sendMetro({ on: on }).then(function (r) {
      if (r.ok) return;
      metroOn = !on;
      setPressed(metroBtn, !on);
    });
  }

  // Beat flash on the button doubles as a silent visual metronome; two
  // strengths mirror the accented/plain sounds.
  var metroFlashOff = null;
  function metroFlash(accent) {
    metroBtn.dataset.beat = accent ? "1" : "2";
    clearTimeout(metroFlashOff);
    metroFlashOff = setTimeout(function () { metroBtn.removeAttribute("data-beat"); }, 110);
  }

  // metroFrame aims the beat flash from a meter frame. Frames come every
  // ~80 ms, too coarse to flash on arrival (a flash up to 80 ms late reads
  // as a sloppy beat), so each frame says how long until the next beat and
  // re-aims one timer at it. metroFlashed counts the beats of this run
  // already flashed, so a beat is flashed once: by the timer, or, when a
  // frame shows a beat the timer did not cover (the run's first, or a late
  // timer), by the frame at once.
  //
  //   frame:  beat=5 next=30ms ──► timer(30ms) flashes beat 6, flashed=6
  //   frame:  beat=6 next=..   ──► nothing to catch up; re-aim at beat 7
  var metroFlashed = 0, metroFlashTimer = null;
  function metroFrame(m) {
    clearTimeout(metroFlashTimer);
    // Kept for new count-ins (newBeatClock), and handed to every running
    // one to re-aim (N-060), before anything below can return.
    metroLast = m || null;
    metroLastAt = performance.now();
    metroFollowers.slice().forEach(function (f) { f.frame(metroLast, metroLastAt); });
    if (!metroBtn) return;
    // The frame also says whether the metronome runs (m is absent while it
    // is off), which heals a key that missed a push: this tab was hidden,
    // its stream closed, while another tab switched the metronome.
    if (metroOn !== !!m && Date.now() > metroHoldUntil) {
      metroOn = !!m;
      setPressed(metroBtn, metroOn);
    }
    if (!m) { metroFlashed = 0; return; }
    var per = m.per || 4;
    if (m.beat < metroFlashed) metroFlashed = 0; // restarted between frames
    if (m.beat > metroFlashed) {
      // The beat that just sounded sits one before the next in the bar.
      metroFlash((m.pos + per - 1) % per === 0);
      metroFlashed = m.beat;
    }
    if (m.next >= 0) {
      metroFlashTimer = setTimeout(function () {
        metroFlash(m.pos === 0);
        metroFlashed = m.beat + 1;
      }, m.next);
    }
  }

  // ---- count-ins and the demo on the metronome's grid (N-057/9, N-060) -----
  // Both count-ins (REC, and the tutorial's Start and Listen) used to time a
  // bar of browser timers from the button press. With the metronome running
  // they skipped their own clicks, since the engine already sounds every
  // beat, but kept the press-relative timing, so the take, the lesson or the
  // demo started at an arbitrary offset from the clicks the player hears.
  // While the metronome runs they now start on one of its bar lines.
  //
  // N-059 planned that from the one frame read at the press and then ran
  // fixed timers, so a tempo edit, meter change or tap re-phase during the
  // count-in (or the Listen demo) moved the engine's beats but not the
  // browser's timers. Now every event is keyed to an engine beat index and
  // each meter frame re-aims the events still pending (N-060), the way the
  // CLICK flash re-aims at `next`:
  //
  //   meter frame {beat, next, bpm, per}
  //        │
  //        ▼
  //   metroFrame ──► each following schedule:
  //                    clock ← (t = arrival + next, b = beat, beatMs, per)
  //                    one timer ← the earliest pending event
  //
  //   event time = clock.t + (event beat − clock.b) · clock.beatMs + offsetMs
  //
  // Beat indexes are the engine's own: `beat` in a frame is the 0-based
  // index of the next click, and index i is the accent when i % per == 0
  // (audio/click.go, metronome.go). The engine keeps counting through a
  // tempo change (phase kept) and a re-phase (bar position kept), so an
  // index still names the same click afterwards and only its time moves.
  // A meter change keeps the indexes but moves the bar lines; the count-in
  // handles that itself (startCountIn).
  //
  // Each re-aim carries the latest frame's error: up to one audio block
  // (`next` is counted from the end of the last block, and the frame is read
  // some time after it), plus however late the frame reached this page.
  // That is a few ms at usual block sizes. It is the flash's error too, and
  // it doesn't accumulate: the next frame replaces it.

  // metroLast is the metronome part of the latest meter frame (null while
  // the metronome is off), and metroLastAt the performance.now() it arrived
  // at. performance.now(), not Date.now(): it is monotonic, so a wall-clock
  // adjustment can't shift the projection.
  var metroLast = null, metroLastAt = 0;

  // A frame older than this no longer locates the beat. Frames come every
  // ~80 ms, so a gap this long means the stream dropped (the tab was hidden,
  // the server restarted) and any tempo change since would be missed.
  var METRO_GRID_MAX_AGE_MS = 500;

  // Schedules whose clock follows the engine. metroFrame hands each frame
  // to every one. A schedule joins while it has events pending on a live
  // clock, and leaves when it runs out, is cancelled or its clock detaches.
  var metroFollowers = [];

  // A beat clock maps beat indexes to performance.now() times: beat b
  // sounds at t, and every beat is beatMs long. per is the meter, for the
  // accent and the bar lines. live: it still follows the engine's frames.
  function beatTime(c, beat) { return c.t + (beat - c.b) * c.beatMs; }
  // beatAt is the inverse: the beat position (fractional) at a time.
  function beatAt(c, time) { return c.b + (time - c.t) / c.beatMs; }

  // newBeatClock is the clock for a new count-in or demo. While the
  // metronome runs and a fresh frame locates its beat, that is the engine's
  // grid, live. Otherwise it is a browser clock: beat 0 at `now`, the BPM
  // input's tempo and the meter select's beats, never re-aimed. That covers
  // the metronome being off, the engine not having sounded a beat of this
  // run yet (next == -1, which is also all the UI harness ever sends, as it
  // has no audio callback), and a stale stream.
  function newBeatClock(now) {
    var m = metroLast;
    if (metroOn && m && m.next >= 0 && m.bpm > 0 && now - metroLastAt <= METRO_GRID_MAX_AGE_MS) {
      return { t: metroLastAt + m.next, b: m.beat, beatMs: 60000 / m.bpm, per: m.per || 4, live: true };
    }
    return { t: now, b: 0, beatMs: metroIntervalMs(), per: metroBeatsPerBar(), live: false };
  }

  // followFrame re-anchors a live clock on a frame. A frame that doesn't
  // continue the same run detaches the clock instead, leaving it frozen at
  // its last anchor, so pending events still play out on the grid they
  // were aimed at:
  //   - no metro part: the metronome was stopped (the browser then clicks
  //     the rest of a count-in itself, see startCountIn);
  //   - next == -1, or a beat index lower than the clock's: a new run
  //     started (a stop and start), whose indexes restart at 0 and no
  //     longer name the beats the events were keyed to.
  function followFrame(c, m, at) {
    if (!c.live) return;
    if (!m || !(m.next >= 0) || !(m.bpm > 0) || m.beat < c.b) {
      c.live = false;
      return;
    }
    c.t = at + m.next;
    c.b = m.beat;
    c.beatMs = 60000 / m.bpm;
    c.per = m.per || 4;
  }

  // beatSchedule runs callbacks at beat positions on a clock: at(beat,
  // offsetMs, fn) runs fn at beatTime(beat) + offsetMs. beat may be
  // fractional (a demo started off the grid, a half-beat step). One timer
  // is aimed at the earliest pending event and re-aimed after every add,
  // every firing and every frame, so a tempo change reaches every event not
  // yet played. When the timer fires, every event already due runs, earliest
  // first (ties in the order added), including any that a callback adds for
  // the same moment. That is how the count-in's last beat hands over to the
  // demo's first note without a timer hop.
  //
  // Each event runs exactly once: it is removed before it runs, so a frame
  // that moves a played beat later can't play it again.
  function beatSchedule(clock) {
    var events = [], timer = null, following = false;
    var s = { clock: clock, cancelled: false };

    function follow(on) {
      if (on === following) return;
      following = on;
      if (on) metroFollowers.push(s);
      else metroFollowers.splice(metroFollowers.indexOf(s), 1);
    }
    function due(e) { return beatTime(clock, e.beat) + e.offsetMs; }
    function aim() {
      clearTimeout(timer);
      timer = null;
      if (s.cancelled || !events.length) return follow(false);
      follow(clock.live);
      var first = Infinity;
      events.forEach(function (e) { first = Math.min(first, due(e)); });
      timer = setTimeout(fire, Math.max(0, first - performance.now()));
    }
    function fire() {
      timer = null;
      for (;;) {
        // 1 ms of slack: a timer may fire a fraction early by
        // performance.now(), and re-arming for 0.3 ms would only add a hop.
        var now = performance.now() + 1, k = -1;
        for (var j = 0; j < events.length; j++) {
          if (due(events[j]) <= now && (k < 0 || due(events[j]) < due(events[k]))) k = j;
        }
        if (k < 0) break;
        events.splice(k, 1)[0].fn();
        if (s.cancelled) return;
      }
      aim();
    }

    s.at = function (beat, offsetMs, fn) {
      events.push({ beat: beat, offsetMs: offsetMs, fn: fn });
      aim();
    };
    s.cancel = function () {
      s.cancelled = true;
      events = [];
      aim();
    };
    s.frame = function (m, at) {
      followFrame(clock, m, at);
      aim();
    };
    return s;
  }

  // startCountIn starts a count-in and returns its schedule (cancel() stops
  // it). onBeat(left) shows the beats left (at once, then on every counted
  // beat); done(schedule, startBeat) runs at the start, with the schedule
  // so the Listen demo can carry on on the same clock.
  //
  // Metronome off (a browser clock): one bar of the meter from the press,
  // at the BPM input's tempo, clicks posted by the browser. Unchanged.
  //
  // Metronome running: the engine already clicks, so the count-in only
  // picks where on its grid the start falls. It is the first bar line at
  // least half a bar from the press (4/4 shown; ▼ is the press, the digits
  // the countdown, one per click):
  //
  //   just after a bar line   | 1 ▼ 2   3   4 | 1
  //                                 3   2   1   start
  //
  //   late in the bar         | 1   2   3 ▼ 4 | 1   2   3   4 | 1
  //                                         5   4   3   2   1   start
  //
  // That is the old bar-from-the-press count-in snapped to the nearest bar
  // line, so it lasts ½ to 1½ bars (exactly 1 with the metronome off). The
  // other reading of "next bar line", always the very next one, would start
  // the take with no warning on a press just before it; always waiting for
  // a whole bar to count would add up to a bar of waiting for nothing.
  //
  // The start is a beat index (target), and the counted beats run one at a
  // time, each scheduling the next, so both follow the engine as frames
  // re-aim them. A meter change moves the bar lines but not the indexes, so
  // each beat first checks that target is still a bar line, and if not
  // moves it to the next one of the new meter. Later only, never earlier:
  // the player is never left with less warning than the countdown showed.
  //
  // At each counted beat the browser posts the click itself unless the
  // metronome is running: a running metronome already sounds that beat,
  // and a second stream would smear it. The check runs at each beat, not
  // once at the press, so if the player stops the metronome mid count-in,
  // the browser clicks the rest on the same grid (the clock is frozen, not
  // dropped) and the count still sounds.
  //
  // Previous scheme (N-059), kept for reference: a plan from one frame,
  // played with fixed timers.
  //   n = (per - pos) % per; if (nextIn + n*beatMs < per*beatMs/2) n += per;
  //   for (i = 0; i < n; i++) setTimeout(click+onBeat(n-i), nextIn + i*beatMs);
  //   setTimeout(done(beatMs), nextIn + n*beatMs);
  function startCountIn(onBeat, done) {
    var now = performance.now();
    var s = beatSchedule(newBeatClock(now));
    var c = s.clock;
    // The first click at or after the press. On a browser clock that is
    // beat 0, the press itself.
    var first = Math.ceil(beatAt(c, now));
    var target = Math.ceil(first / c.per) * c.per;
    if (beatTime(c, target) - now < c.per * c.beatMs / 2) target += c.per;

    function tick(i) {
      if (target % c.per) target += c.per - target % c.per;
      if (i >= target) return done(s, target);
      if (!metroOn) post("/api/click", { accent: i % c.per === 0 });
      onBeat(target - i);
      s.at(i + 1, 0, function () { tick(i + 1); });
    }
    onBeat(target - first);
    s.at(first, 0, function () { tick(first); });
    return s;
  }

  // scheduleNow is a schedule with no count-in, for "start on the spot"
  // (the tutorial's Count-in box unchecked): done-style (schedule, beat of
  // now). On a live clock the beat is fractional. The demo then keeps its
  // offset from the clicks but follows the engine's tempo.
  function scheduleNow(done) {
    var now = performance.now();
    var s = beatSchedule(newBeatClock(now));
    done(s, beatAt(s.clock, now));
    return s;
  }

  // applyMetroCtl shows another tab's metronome change ("ctl" push). The
  // BPM input is left alone while it has focus: the player is typing in it.
  function applyMetroCtl(p, v) {
    if (!metroBtn) return;
    if (p === "on") {
      metroOn = v >= 0.5;
      setPressed(metroBtn, metroOn);
    } else if (p === "bpm" && document.activeElement !== metroBpm) {
      metroBpm.value = String(v);
    } else if (p === "beats" && metroBeats) {
      metroBeats.value = String(v);
    }
  }

  // Tempo edits retune the running clock without a restart; the engine
  // keeps the beat's phase, so the change takes hold mid-beat. Typing passes
  // through out-of-range values on its way to a real one ("1", "12",
  // "120"), so "input" only sends in-range values, after a short pause;
  // "change" (Enter, blur, a spinner click) always sends, clamped, and
  // shows the clamped tempo the engine will actually run.
  var metroBpmTimer = null;
  if (metroBpm) {
    metroBpm.addEventListener("input", function () {
      clearTimeout(metroBpmTimer);
      var bpm = parseFloat(metroBpm.value);
      if (!(bpm >= 30 && bpm <= 300)) return;
      metroBpmTimer = setTimeout(function () { sendMetro({ bpm: bpm }); }, 150);
    });
    metroBpm.addEventListener("change", function () {
      clearTimeout(metroBpmTimer);
      if (!isFinite(parseFloat(metroBpm.value))) return;
      metroBpm.value = String(metroBpmValue());
      sendMetro({ bpm: metroBpmValue() });
    });
  }
  if (metroBeats) metroBeats.addEventListener("change", function () {
    sendMetro({ beats: metroBeatsPerBar() });
  });

  // Persist the tempo so it survives a restart: the server loads the saved
  // value into the engine at startup and renders the engine's tempo into the
  // input. Only the tab that made a change saves it; a value pushed from
  // another tab is written without a "change" event, so it is not saved
  // twice. A dedicated 400ms trailing debounce (not the shared 30ms param
  // window) because tap-tempo rewrites the value roughly twice a second —
  // one write lands after the run settles instead of one per tap.
  var metroSaveTimer = null;
  function saveMetroBpm() {
    clearTimeout(metroSaveTimer);
    metroSaveTimer = setTimeout(function () {
      var bpm = Math.round(parseFloat(metroBpm.value));
      if (!isFinite(bpm)) return; // half-typed edits just don't persist
      bpm = Math.max(30, Math.min(300, bpm));
      post("/api/setting", { key: "metro.bpm", value: String(bpm) });
    }, 400);
  }

  // "change" (not "input") so typing persists on commit — Enter, blur, or a
  // spinner click — never per keystroke.
  if (metroBpm) metroBpm.addEventListener("change", saveMetroBpm);

  // Beats-per-bar persists too. No debounce: a select fires exactly one
  // change per pick, and a pushed value (applyMetroCtl) fires none.
  if (metroBeats) metroBeats.addEventListener("change", function () {
    post("/api/setting", { key: "metro.beats", value: metroBeats.value });
  });

  // Tap tempo shares the CLICK button with on/off rather than adding a
  // second button. Every press is timestamped; presses 1 and 2 toggle as
  // usual, and only a 3rd press inside the 2s window confirms a tap run —
  // from then on presses set BPM instead of toggling. Requiring three
  // presses keeps an accidental quick double-toggle from rewriting the
  // tempo, and because two toggles net back to the starting state, the
  // tap run begins from whatever on/off state the user was already in.
  // A pause longer than the window ends the run; the next press toggles.
  var tapTimes = [];
  var TAP_GAP_MS = 2000; // slowest tappable tempo = 30bpm, matching the input's min

  if (metroBtn) metroBtn.addEventListener("click", function () {
    var now = performance.now();
    if (tapTimes.length && now - tapTimes[tapTimes.length - 1] > TAP_GAP_MS) {
      tapTimes = [];
    }
    tapTimes.push(now);
    // Keep only the last 5 taps (4 gaps): averaging a short window means a
    // mid-run tempo correction takes hold within a few taps instead of
    // being dragged back by the whole history.
    if (tapTimes.length > 5) tapTimes.shift();

    if (tapTimes.length < 3) {
      metroSet(!metroOn);
      return;
    }

    // Confirmed tap run: mean gap over the window → BPM. (last-first)/(n-1)
    // is the mean of the individual gaps without building the list.
    var span = tapTimes[tapTimes.length - 1] - tapTimes[0];
    var bpm = Math.round((60000 * (tapTimes.length - 1)) / span);
    metroBpm.value = Math.max(30, Math.min(300, bpm));
    // Programmatic value writes fire no "change" event, so persist explicitly.
    saveMetroBpm();
    // Reuse the beat flash (dim strength) as visual tap feedback.
    metroFlash(false);
    // Send the new tempo and re-phase: if the metronome is running the
    // engine puts the next beat one beat after this tap (plus the post's
    // trip, a millisecond or two locally), so the click falls in step with
    // the hand instead of keeping its old phase at the new tempo. The
    // engine ignores the re-phase while the metronome is off.
    sendMetro({ bpm: metroBpmValue(), rephase: true });
  });

  // ---- getting-started tour ------------------------------------------------
  // The server owns the step catalog (/api/tour, already filtered to what this
  // instance can demonstrate); this block owns everything positional. Each step
  // names a live element by selector, so the tour spotlights the real control
  // rather than a picture of it — and a selector that stops matching skips its
  // step instead of describing something that isn't on screen.
  //
  // Two deliberate choices shape the rest of the code:
  //
  //   - The overlay never blocks the page. The dim is one element's outward
  //     box-shadow, so the spotlit control stays clickable and "try it now"
  //     tips are honest.
  //   - Because it doesn't block, the reader can trigger a structural change
  //     (swap a source, add a module) that reloads the page mid-tour. The step
  //     index rides sessionStorage, so the tour reopens where it left off
  //     instead of punishing curiosity.
  //   - Steps carrying an action (step.do) are verified rather than merely
  //     suggested: the client watches the live page and ticks the task line
  //     the moment the reader does it. Ticking never advances the tour — see
  //     tourWatch below for why that restraint is deliberate.
  //   - A returning reader is not shown the whole tour again when it grows
  //     (N-027). The page carries the catalog version they last finished
  //     (data-seen) and the current one (data-version); steps introduced in
  //     between get a what's-new run on load, scoped to just those steps,
  //     with Done after the last of them and their sections marked "new" in
  //     the picker. The Tour button always runs the whole tour.

  var tourRoot = document.getElementById("tour");
  if (tourRoot) {
    var tourRing = document.getElementById("tour-ring");
    var tourBalloon = document.getElementById("tour-balloon");
    var tourSectionEl = document.getElementById("tour-section");
    var tourCountEl = document.getElementById("tour-count");
    var tourTitleEl = document.getElementById("tour-title");
    var tourBodyEl = document.getElementById("tour-body");
    var tourTipEl = document.getElementById("tour-tip");
    var tourAskEl = document.getElementById("tour-ask");
    var tourDotsEl = document.getElementById("tour-dots");

    var tourSteps = [];    // catalog, fetched once at page load
    var tourIdx = -1;      // current step; -1 = tour not running
    var tourOpened = [];   // <details> this tour opened, closed again on leaving
    var tourWatchOff = null; // teardown for the current step's detector
    // Both maps are keyed by step title and ride sessionStorage, because the
    // reader completing an ask is frequently the very thing that reloads the
    // page: tourDone remembers which asks are ticked, tourBase what the console
    // looked like when a count/value step opened. Losing either across the
    // reload would silently un-tick the ask that just succeeded.
    var tourDone = tourLoad("tour-done");
    var tourBase = tourLoad("tour-base");

    // Catalog versions, rendered by the server (N-027). tourSeenVer is the
    // version the reader last finished or dismissed, 0 for a first visit;
    // tourVersion is what ending this run records. tourNewOnly scopes the
    // current run to the steps introduced after tourSeenVer. It rides
    // sessionStorage ("tour-new") beside the step index, so a what's-new run
    // interrupted by a reload resumes as one rather than as the full tour.
    var tourSeenVer = parseInt(tourRoot.dataset.seen || "0", 10) || 0;
    var tourVersion = parseInt(tourRoot.dataset.version || "1", 10) || 1;
    var tourNewOnly = false;

    function tourLoad(key) {
      try { return JSON.parse(sessionStorage.getItem(key) || "{}") || {}; }
      catch (_) { return {}; }
    }

    function tourSave(key, obj) {
      try { sessionStorage.setItem(key, JSON.stringify(obj)); } catch (_) {}
    }

    var RING_PAD = 6;      // breathing room between the target and the ring
    var BALLOON_GAP = 14;  // between the ring and the balloon
    var EDGE = 12;         // minimum distance from the viewport edge

    function tourActive() { return tourIdx >= 0; }

    // -- what's new (N-027) ----------------------------------------------------
    // Scoping is per step (a step's since is the version it arrived in, absent
    // meaning 1, the original tour) and only labelled per section, so a step
    // added to an older section is covered the same way as a new section.

    // tourIsNew: the step arrived after the version this reader finished.
    // Never true on a first visit: everything is new then, and marking every
    // section "new" would say nothing, so the full run covers it unmarked.
    function tourIsNew(s) {
      return tourSeenVer > 0 && (s.since || 1) > tourSeenVer;
    }

    function tourInScope(i) {
      return !tourNewOnly || tourIsNew(tourSteps[i]);
    }

    // The indices this run walks, in order: every step, or only the new ones.
    // The count, the dots, Back's floor and the Done label all read it, so a
    // what's-new run of four steps says "2 / 4" and ends after the fourth,
    // rather than "28 / 38" with Next leading into material already seen.
    function tourScope() {
      var out = [];
      for (var i = 0; i < tourSteps.length; i++) if (tourInScope(i)) out.push(i);
      return out;
    }

    function setNewOnly(on) {
      tourNewOnly = on;
      try {
        if (on) sessionStorage.setItem("tour-new", "1");
        else sessionStorage.removeItem("tour-new");
      } catch (_) {}
    }

    // -- collapsed sections --------------------------------------------------
    // Most channel-strip sections ship folded. Opening the ancestors of a
    // target (and closing them again on the way out) keeps a walk down the
    // strip readable without leaving six sections sprung open behind it.

    function openSections(el) {
      var d = el.closest("details");
      while (d) {
        if (!d.open) {
          d.open = true;
          tourOpened.push(d);
        }
        d = d.parentElement ? d.parentElement.closest("details") : null;
      }
    }

    function restoreSections() {
      tourOpened.forEach(function (d) { d.open = false; });
      tourOpened = [];
    }

    // -- geometry ------------------------------------------------------------

    function clamp(v, lo, hi) {
      return hi < lo ? lo : Math.max(lo, Math.min(hi, v));
    }

    function placeRing(el) {
      if (!el) {
        // No target: park a zero-size ring mid-viewport. The shadow still dims
        // the page (the point of a welcome card), and the border collapses to
        // nothing rather than leaving a dot floating in the middle.
        tourRing.dataset.on = "0";
        tourRing.style.left = window.innerWidth / 2 + "px";
        tourRing.style.top = window.innerHeight / 2 + "px";
        tourRing.style.width = "0px";
        tourRing.style.height = "0px";
        return;
      }
      var r = el.getBoundingClientRect();
      tourRing.dataset.on = "1";
      tourRing.style.left = r.left - RING_PAD + "px";
      tourRing.style.top = r.top - RING_PAD + "px";
      tourRing.style.width = r.width + RING_PAD * 2 + "px";
      tourRing.style.height = r.height + RING_PAD * 2 + "px";
    }

    // Try the step's preferred side first, then the others in a fixed order,
    // and take the first that fits the viewport whole. Only if none fits does
    // the balloon fall back to the preferred side clamped into view — better a
    // slightly overlapping balloon than one hanging off the screen.
    function placeBalloon(el, place) {
      var b = tourBalloon.getBoundingClientRect();
      var vw = window.innerWidth, vh = window.innerHeight;
      var left, top;

      if (!el) {
        left = (vw - b.width) / 2;
        top = (vh - b.height) / 2;
      } else {
        var r = el.getBoundingClientRect();
        var at = {
          below: { left: r.left + r.width / 2 - b.width / 2, top: r.bottom + BALLOON_GAP },
          above: { left: r.left + r.width / 2 - b.width / 2, top: r.top - BALLOON_GAP - b.height },
          right: { left: r.right + BALLOON_GAP, top: r.top + r.height / 2 - b.height / 2 },
          left: { left: r.left - BALLOON_GAP - b.width, top: r.top + r.height / 2 - b.height / 2 },
        };
        var order = [place || "below", "below", "right", "above", "left"];
        var pick = at[order[0]] || at.below;
        for (var i = 0; i < order.length; i++) {
          var c = at[order[i]];
          if (!c) continue;
          // Only the placement axis has to fit outright; the other is clamped
          // below, which never pushes the balloon back over its target.
          var fits = (order[i] === "below" || order[i] === "above")
            ? c.top >= EDGE && c.top + b.height <= vh - EDGE
            : c.left >= EDGE && c.left + b.width <= vw - EDGE;
          if (fits) { pick = c; break; }
        }
        left = pick.left;
        top = pick.top;
      }

      tourBalloon.style.left = clamp(left, EDGE, vw - b.width - EDGE) + "px";
      tourBalloon.style.top = clamp(top, EDGE, vh - b.height - EDGE) + "px";
    }

    // Re-run placement without re-running step selection. Bound to scroll
    // (capture, so the horizontally scrolling channel rack counts too) and
    // resize, and a no-op while the tour is closed.
    function tourReposition() {
      if (!tourActive()) return;
      var step = tourSteps[tourIdx];
      var el = step && step.target ? document.querySelector(step.target) : null;
      placeRing(el);
      placeBalloon(el, step && step.place);
    }
    window.addEventListener("scroll", tourReposition, true);
    window.addEventListener("resize", tourReposition);

    // -- verified actions ----------------------------------------------------
    // A step carrying an action (step.do) names what to watch — do.sel, or the
    // step's own target — and which kind of evidence counts. The kinds differ
    // in *when* that evidence exists, which is what lets three of these asks
    // survive the reload that completing them causes:
    //
    //   click / edit    live events, delegated at the document in the capture
    //                   phase so a control re-rendered by a reload is still
    //                   covered without rebinding
    //   state           a selector that matches only once it has happened
    //                   (#metro-btn[data-on="1"], .piano-key[data-on="1"]) —
    //                   which means every input route counts equally: a lit
    //                   piano key looks the same whether it came from the
    //                   mouse, the computer keyboard, or hardware MIDI
    //   count / value   compared against a baseline taken when the step opened
    //                   and kept in sessionStorage; the evidence is the page
    //                   that comes back, not the interaction that left
    //
    // Ticking is deliberately the end of it — no auto-advance. The overlay
    // doesn't block the page, so a reader who just moved the fader is very
    // likely still moving it, and pulling the balloon away mid-sweep would
    // punish exactly the curiosity this design invites. Next lights up instead.

    function tourBaseline(key, read) {
      if (!(key in tourBase)) {
        tourBase[key] = read();
        tourSave("tour-base", tourBase);
      }
      return tourBase[key];
    }

    function tourTick(key) {
      if (tourDone[key]) return;
      tourDone[key] = 1;
      tourSave("tour-done", tourDone);
      paintAsk();
      paintDots();
    }

    // Narrow an observer to the attributes its selector actually mentions.
    // Without this, every meter repaint — a style attribute, twelve times a
    // second — would wake the predicate; with it, an observer watching
    // [data-on] sleeps through the entire meter stream.
    function tourAttrs(sel) {
      var found = sel.match(/\[([a-zA-Z][\w-]*)/g);
      return found ? found.map(function (a) { return a.slice(1); }) : [];
    }

    // Install the current step's detector and return its teardown. Detectors
    // are idempotent — tourTick ignores repeats — so a chatty source (an input
    // event per pointer move) costs nothing after the first.
    function tourWatch(step) {
      var act = step.do;
      if (!act) return null;
      var key = step.title;
      var sel = act.sel || step.target;
      if (!sel || tourDone[key]) return null; // nothing to watch, or already ticked
      var tick = function () { tourTick(key); };

      if (act.kind === "click" || act.kind === "edit") {
        var types = act.kind === "click" ? ["click"] : ["input", "change"];
        var h = function (e) {
          if (e.target && e.target.closest && e.target.closest(sel)) tick();
        };
        types.forEach(function (t) { document.addEventListener(t, h, true); });
        return function () {
          types.forEach(function (t) { document.removeEventListener(t, h, true); });
        };
      }

      // The DOM-reading kinds share one shape: a predicate checked immediately
      // — which is what catches an ask completed on the far side of a reload —
      // and again on every relevant mutation.
      var pred, onChange = null;
      if (act.kind === "state") {
        pred = function () { return !!document.querySelector(sel); };
      } else if (act.kind === "count") {
        var was = tourBaseline(key, function () { return document.querySelectorAll(sel).length; });
        pred = function () { return document.querySelectorAll(sel).length > was; };
      } else if (act.kind === "value") {
        var read = function () {
          var el = document.querySelector(sel);
          return el ? String(el.value) : "";
        };
        var before = tourBaseline(key, read);
        pred = function () { return read() !== before; };
        // A <select> changing value mutates nothing, so this kind needs the
        // event as well as the observer to catch it before any reload.
        onChange = function () { if (pred()) tick(); };
      } else {
        return null; // unknown kind: leave the task unticked rather than guess
      }

      if (pred()) tick();
      var attrs = tourAttrs(sel);
      var opts = { subtree: true, childList: true, attributes: attrs.length > 0 };
      if (attrs.length) opts.attributeFilter = attrs;
      var obs = new MutationObserver(function () { if (pred()) tick(); });
      obs.observe(document.body, opts);
      if (onChange) document.addEventListener("change", onChange, true);

      return function () {
        obs.disconnect();
        if (onChange) document.removeEventListener("change", onChange, true);
      };
    }

    function tourUnwatch() {
      if (tourWatchOff) tourWatchOff();
      tourWatchOff = null;
    }

    // -- painting ------------------------------------------------------------

    function paintDots() {
      tourDotsEl.innerHTML = "";
      tourSteps.forEach(function (s, i) {
        // A what's-new run shows only its own steps' dots: a dot is a jump,
        // and one into old material would quietly leave the scoped run.
        if (!tourInScope(i)) return;
        var dot = document.createElement("button");
        dot.className = "tour-dot";
        dot.title = s.title;
        // done = you have been here; did = you completed this step's ask.
        if (i < tourIdx) dot.dataset.done = "1";
        if (tourDone[s.title]) dot.dataset.did = "1";
        if (i === tourIdx) dot.dataset.cur = "1";
        dot.addEventListener("click", function () { tourGo(i, i > tourIdx ? 1 : -1); });
        tourDotsEl.appendChild(dot);
      });
    }

    // The task line, its checkbox, and the only reward for ticking it: Next
    // lights up. Called on every step and again whenever an ask completes.
    function paintAsk() {
      var step = tourSteps[tourIdx];
      var act = step && step.do;
      tourAskEl.textContent = act ? act.ask : "";
      tourAskEl.dataset.on = act ? "1" : "0";
      var did = !!(act && tourDone[step.title]);
      tourAskEl.dataset.did = did ? "1" : "0";
      document.getElementById("tour-next").dataset.ready = did ? "1" : "0";
    }

    // fillSections lists the tour's sections in order, once per load of the
    // steps (the server may drop steps, and with them whole sections). Each
    // option's value is the section name; picking one jumps to its first
    // step (N-028). A section holding any step newer than the reader's last
    // finished version reads "· new" (N-027) — in the list and, since a
    // select shows its chosen option, in the balloon head too — until a run
    // ends and records the current version, which refills the list unmarked.
    function fillSections() {
      tourSectionEl.innerHTML = "";
      var opts = {};
      tourSteps.forEach(function (s) {
        var o = opts[s.section];
        if (!o) {
          o = opts[s.section] = document.createElement("option");
          o.value = s.section;
          o.textContent = "◈ " + s.section;
          tourSectionEl.appendChild(o);
        }
        // Checked on every step, not just the section's first: a step added
        // to an older section marks it too.
        if (tourIsNew(s) && !o.dataset.isNew) {
          o.dataset.isNew = "1";
          o.textContent += " · new";
        }
      });
    }
    tourSectionEl.addEventListener("change", function () {
      var want = tourSectionEl.value;
      // Picking a section with nothing new in it from a what's-new run is
      // asking for the tour itself, so the run widens to all steps; Done then
      // comes at the real end. Picking another new section stays scoped.
      var opt = tourSectionEl.selectedOptions[0];
      if (tourNewOnly && !(opt && opt.dataset.isNew)) setNewOnly(false);
      for (var i = 0; i < tourSteps.length; i++) {
        if (tourSteps[i].section === want && tourInScope(i)) {
          // Searching forward from the section's first step: a step whose
          // target is missing is skipped, as with Next.
          tourGo(i, 1);
          return;
        }
      }
    });

    function paintStep(step, el) {
      // Position, floor and end are all within the run's scope: the whole
      // catalog normally, only the new steps in a what's-new run.
      var scope = tourScope();
      tourSectionEl.value = step.section;
      tourCountEl.textContent = scope.indexOf(tourIdx) + 1 + " / " + scope.length;
      tourTitleEl.textContent = step.title;
      tourBodyEl.textContent = step.body;
      tourTipEl.textContent = step.tip || "";
      tourTipEl.dataset.on = step.tip ? "1" : "0";
      paintAsk(); // before measuring: a task line changes the balloon's height
      document.getElementById("tour-back").disabled = tourIdx === scope[0];
      document.getElementById("tour-next").textContent =
        tourIdx === scope[scope.length - 1] ? "Done" : "Next";
      paintDots();

      // Measure after the text lands: the balloon's height depends on it.
      placeRing(el);
      placeBalloon(el, step.place);
    }

    // -- navigation ----------------------------------------------------------

    // Move to step i, searching onward in `dir` past any step whose target is
    // gone or hidden — a channel whose source was switched no longer has an
    // oscillator row, and a step about one is not worth stopping on. Steps
    // outside a what's-new run's scope are passed over the same way, which is
    // what makes Next from its last step fall off the end and finish it.
    function tourGo(i, dir) {
      dir = dir || 1;
      restoreSections();
      tourUnwatch();

      while (i >= 0 && i < tourSteps.length) {
        var step = tourSteps[i];
        if (!tourInScope(i)) {
          i += dir;
          continue;
        }
        if (!step.target) {
          tourIdx = i;
          tourShow(step, null);
          return;
        }
        var el = document.querySelector(step.target);
        if (el) {
          // Open collapsed ancestors before measuring: a control inside a
          // folded section reports zero height and would look hidden.
          openSections(el);
          el.scrollIntoView({ block: "center", inline: "center" });
          if (el.getBoundingClientRect().height > 0) {
            tourIdx = i;
            tourShow(step, el);
            return;
          }
          restoreSections(); // genuinely hidden — leave the section as found
        }
        i += dir;
      }

      // Off the end forward means the reader finished; off the start backward
      // just means Back from the first usable step, so re-enter from the top.
      if (dir > 0) tourEnd(true);
      else tourGo(0, 1);
    }

    function tourShow(step, el) {
      paintStep(step, el);
      try { sessionStorage.setItem("tour-step", String(tourIdx)); } catch (_) {}
      tourWatchOff = tourWatch(step);
    }

    // newOnly scopes the run to the steps added since the reader's last
    // finished version; every other caller (the Tour button, a first visit)
    // gets the whole tour.
    function tourStart(i, newOnly) {
      if (!tourSteps.length) return;
      setNewOnly(!!newOnly);
      tourRoot.dataset.open = "1";
      tourGo(clamp(i || 0, 0, tourSteps.length - 1), 1);
    }

    // done=true records the tour as seen so it stops auto-opening; dismissing
    // it early counts too, because someone who closed it once does not want it
    // reopening on every page reload.
    function tourEnd(done) {
      restoreSections();
      tourUnwatch();
      tourIdx = -1;
      tourRoot.dataset.open = "0";
      // Ticked asks and their baselines belong to this run of the tour, so
      // they leave with it: reopening starts from empty checkboxes rather
      // than from a page that happens to still be muted from last time.
      tourDone = {};
      tourBase = {};
      setNewOnly(false);
      try {
        sessionStorage.removeItem("tour-step");
        sessionStorage.removeItem("tour-done");
        sessionStorage.removeItem("tour-base");
      } catch (_) {}
      // Ending any run, full or what's-new, finished or dismissed, records
      // the current catalog version: whatever it held has now been offered.
      // The "new" marks are spent with it, so the picker is refilled plain.
      if (done && tourSeenVer < tourVersion) {
        tourSeenVer = tourVersion;
        tourRoot.dataset.seen = String(tourVersion);
        post("/api/setting", { key: "tour.seen", value: String(tourVersion) });
        fillSections();
      }
    }

    document.getElementById("tour-btn").addEventListener("click", function () {
      if (tourActive()) tourEnd(true);
      else tourStart(0);
    });
    document.getElementById("tour-next").addEventListener("click", function () {
      if (tourIdx >= tourSteps.length - 1) tourEnd(true);
      else tourGo(tourIdx + 1, 1);
    });
    document.getElementById("tour-back").addEventListener("click", function () {
      tourGo(tourIdx - 1, -1);
    });
    document.getElementById("tour-close").addEventListener("click", function () {
      tourEnd(true);
    });

    // Arrow keys page through, Esc leaves. Skipped while a form control has
    // focus so arrows still nudge the slider or spinner the reader is holding
    // — the tour is meant to be used with one hand on the console.
    document.addEventListener("keydown", function (e) {
      if (!tourActive() || e.metaKey || e.ctrlKey || e.altKey) return;
      var t = e.target;
      if (t && (t.tagName === "INPUT" || t.tagName === "SELECT" || t.tagName === "TEXTAREA")) return;
      if (e.key === "Escape") { e.preventDefault(); tourEnd(true); }
      else if (e.key === "ArrowRight") { e.preventDefault(); tourGo(tourIdx + 1, 1); }
      else if (e.key === "ArrowLeft") { e.preventDefault(); tourGo(tourIdx - 1, -1); }
    });

    fetch("/api/tour").then(function (r) { return r.json(); }).then(function (d) {
      tourSteps = d || [];
      if (!tourSteps.length) return;
      fillSections();

      // A stored index means the page reloaded under a running tour (the
      // reader changed a source or added a module), so resume there, in the
      // same scope. Otherwise a profile that has never seen the tour gets it
      // opened for them — that's the whole point of a getting-started tour —
      // and one that finished an older version gets a run of what was added
      // since (N-027). A new step this instance filtered out (its capability
      // is absent) is not in tourSteps, so it opens nothing, and the version
      // stays unrecorded until a run that does have something to show ends.
      var resume = null, resumeNew = false;
      try {
        resume = sessionStorage.getItem("tour-step");
        resumeNew = sessionStorage.getItem("tour-new") === "1";
      } catch (_) {}
      if (resume !== null) tourStart(parseInt(resume, 10) || 0, resumeNew);
      else if (!tourSeenVer) tourStart(0, false);
      else if (tourSteps.some(tourIsNew)) tourStart(0, true);
    }).catch(function (e) { console.error("tour", e); });
  }

  // ---- meters via SSE ------------------------------------------------------

  // Map a linear level onto meter height through dB: (db+60)/60 puts -60dB
  // at the bottom and 0dBFS at the top, matching how console meters read.
  function levelPct(lin) {
    if (lin <= 0.000001) return 0;
    var db = 20 * Math.log10(lin);
    return Math.max(0, Math.min(1, (db + 60) / 60)) * 100;
  }

  // Meter elements, looked up once. paintMeter runs for every strip ~12.5
  // times a second; it used to run three document-wide querySelector calls
  // per meter per frame (about 40 per frame). The page reloads on every
  // structural change, so a cache built on first use stays valid. Each
  // entry also remembers the last painted values: writes are quantized to
  // half a percent and skipped when unchanged, so an idle console stops
  // invalidating style and layout altogether.
  var meterEls = {};
  function meterEl(key) {
    if (!(key in meterEls)) {
      var root = document.querySelector('.meter[data-meter="' + key + '"]');
      meterEls[key] = root ? {
        rms: root.querySelector(".meter-rms"),
        peak: root.querySelector(".meter-peak"),
        r: -1, p: -1,
      } : null;
    }
    return meterEls[key];
  }

  function paintMeter(key, peak, rms) {
    var m = meterEl(key);
    if (!m || !m.rms || !m.peak) return;
    var r = Math.round(levelPct(rms) * 2) / 2;
    var p = Math.round(levelPct(peak) * 2) / 2;
    if (r !== m.r) { m.rms.style.height = r + "%"; m.r = r; }
    if (p !== m.p) { m.peak.style.bottom = p + "%"; m.p = p; }
  }

  // Strip fault badges: the engine silences and resets a strip whose audio
  // goes non-finite or whose insert panics. Mark it so a channel that went
  // quiet points at its cause; the badge clears on reload.
  var faultSeen = {};
  function markFault(id, count) {
    if (!count || faultSeen[id] === count) return;
    var first = faultSeen[id] === undefined;
    faultSeen[id] = count;
    var strip = document.querySelector('.strip[data-strip="' + id + '"]');
    if (strip) {
      strip.dataset.fault = "1";
      var head = strip.querySelector(".strip-head");
      if (head) head.title = "Audio fault: this channel produced invalid audio (NaN/Inf) " +
        "or one of its modules crashed. It was silenced and reset; a crashed module is " +
        "bypassed until removed. Check the source and the module chain.";
    }
    if (first) toast("Channel " + id + " had an audio fault and was silenced. " +
      "Check its source and modules.", "error");
  }

  var connDot = document.getElementById("conn-dot");
  var es = null;
  var recErrorShown = "";

  // The meter stream is opened only while the tab is visible. Each open
  // EventSource holds one of the browser's six HTTP/1.1 connections to the
  // server; six tabs used to exhaust them, and every POST (faders, notes,
  // REC) then queued forever with no error. A hidden tab has nothing to
  // paint anyway. Reconnecting resyncs everything, since each frame carries
  // the full state (levels, recording, transport).
  function connectMeters() {
    if (es) return;
    es = new EventSource("/events");
    es.onopen = function () { if (connDot) connDot.dataset.live = "1"; };
    es.onerror = function () { if (connDot) connDot.dataset.live = "0"; };
    es.onmessage = onEvent;
  }
  function disconnectMeters() {
    if (!es) return;
    es.close();
    es = null;
    if (connDot) connDot.dataset.live = "0";
    if (pianoRemote) pianoRemote.clear();
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) disconnectMeters();
    else connectMeters();
  });

  // One stream carries everything the server pushes (web/push.go): meter
  // frames, other tabs' control changes, piano keys, and "structure
  // changed" notices.
  function onEvent(e) {
    var msg;
    try { msg = JSON.parse(e.data); } catch (_) { return; }
    if (!msg || !msg.data) return;
    switch (msg.type) {
      case "meters": return onMeters(msg.data);
      case "ctl": return onCtl(msg.data);
      case "note": return onNote(msg.data);
      case "stale": return onStale(msg.data);
    }
  }

  // ---- console state pushed from other tabs (N-025, N-042) ----

  // lastGen is the gen of the last "ctl"/"stale" event this tab applied.
  // Meter frames repeat the server's current gen, broadcast in order with
  // those events, so a frame with a different gen means this tab missed
  // changes: its stream was closed while hidden, or its queue overflowed.
  // Changes are pushed, not snapshotted, so the honest fix is a reload,
  // which the toast asks for once per gap. null until the first frame: the
  // page was rendered from current state just before the stream opened.
  var lastGen = null;
  function warnMissed() {
    toast("Controls were changed while this tab wasn't listening. Reload to see the current settings.", "warn");
  }
  // checkGen: a meter frame repeats the current gen.
  function checkGen(gen) {
    if (typeof gen !== "number") return;
    if (lastGen !== null && gen !== lastGen) warnMissed();
    lastGen = gen;
  }
  // eventGen: each "ctl"/"stale" event is exactly one past the last.
  function eventGen(gen) {
    if (typeof gen !== "number") return;
    if (lastGen !== null && gen !== lastGen + 1) warnMissed();
    lastGen = gen;
  }

  // heldEl is the control under a pressed pointer. Another tab's change to
  // it is skipped while it is held: the hand on it wins, and its next move
  // is posted (and pushed to the other tab) anyway.
  var heldEl = null;
  document.addEventListener("pointerdown", function (e) { heldEl = e.target; }, true);
  document.addEventListener("pointerup", function () { heldEl = null; }, true);
  document.addEventListener("pointercancel", function () { heldEl = null; }, true);

  function onCtl(d) {
    eventGen(d.gen);
    (d.ch || []).forEach(function (c) {
      // Inserts are named by instance ID when the server sends one (it
      // always does for modules); position only as a fallback.
      var id = String(c.id || 0), idx = c.t === "mod" ? String(c.mid || c.idx || 0) : "";
      var key = ctlKey(c.t, id, idx, c.p);
      if (d.src === tabId && sentRecently(key)) return; // our own echo
      if (pending[key]) return; // being moved here right now (debounce in flight)
      applyCtl(c, id, idx);
    });
  }

  // Selects that post through data-role handlers rather than the generic
  // data-param path, by the param name the server pushes.
  var ctlSelectRole = {
    "synth.preset": "synth-preset",
    "sfont.program": "sfont-program",
    "sfont.kit": "sfont-kit",
  };

  // applyCtl sets one control to a pushed value without posting it back:
  // it writes .value/.checked/data-on directly and never dispatches
  // input/change, so no listener here sends it to the server again.
  function applyCtl(c, id, idx) {
    var el;
    if (c.t === "metro") return applyMetroCtl(c.p, c.v);
    if (c.p === "mute" && (c.t === "ch" || c.t === "grp")) {
      el = document.querySelector('.mute-btn[data-target="' + c.t + '"][data-id="' + id + '"]');
      if (el) setPressed(el, c.v >= 0.5);
      return;
    }
    if (c.p === "solo" && c.t === "ch") {
      el = document.querySelector('.solo-btn[data-target="ch"][data-id="' + id + '"]');
      if (el) setPressed(el, c.v >= 0.5);
      paintSoloClear();
      return;
    }
    if (c.t === "ch" && c.p === "group") {
      el = document.querySelector('select[data-role="group-select"][data-id="' + id + '"]');
      if (el) el.value = String(c.v);
      return;
    }
    if (c.t === "src" && ctlSelectRole[c.p]) {
      el = document.querySelector('select[data-role="' + ctlSelectRole[c.p] + '"][data-id="' + id + '"]');
      if (el) el.value = String(c.v);
      return;
    }
    var sel = '[data-target="' + c.t + '"][data-param="' + CSS.escape(c.p) + '"]';
    if (c.t !== "master") sel += '[data-id="' + id + '"]';
    if (c.t === "mod") sel += (c.mid ? '[data-mid="' : '[data-idx="') + idx + '"]';
    // Every match, not the first: a param can have more than one control
    // (the crossfader panel mirrors a strip's cross_fader position, N-026).
    document.querySelectorAll(sel).forEach(function (el) {
      if (el === heldEl) return;
      if (el.type === "checkbox") {
        el.checked = c.v >= 0.5;
        if (c.p === "sfont.drums") paintDrumLabels(); // no change event fires here
      } else if (el.type === "range") {
        el.value = sliderPos(el, c.v);
        updateReadout(el, c.v);
      }
    });
    if (c.t === "mod" && c.p === "side") paintXfadeSides();
  }

  // paintXfadeSides relists which channels ride each end of the crossfader
  // panel (N-026) from the strips' cross_fader Side sliders: < 0.5 is A.
  function paintXfadeSides() {
    var a = document.getElementById("xf-a"), b = document.getElementById("xf-b");
    if (!a || !b) return;
    var sideA = [], sideB = [];
    document.querySelectorAll('input[data-module="cross_fader"][data-param="side"]').forEach(function (el) {
      var strip = el.closest(".strip");
      var nameEl = strip && strip.querySelector(".strip-name");
      var name = nameEl ? nameEl.textContent : "Ch " + el.dataset.id;
      (sliderValue(el) >= 0.5 ? sideB : sideA).push(name);
    });
    a.textContent = sideA.join(", ") || "—";
    b.textContent = sideB.join(", ") || "—";
  }
  document.addEventListener("input", function (e) {
    var t = e.target;
    if (t.dataset && t.dataset.module === "cross_fader" && t.dataset.param === "side") paintXfadeSides();
  });

  // sliderPos is sliderValue's inverse: the position a range input needs to
  // show value v (log sliders run 0..1000 between data-min and data-max).
  function sliderPos(el, v) {
    if (el.dataset.log === "1") {
      var min = parseFloat(el.dataset.min), max = parseFloat(el.dataset.max);
      if (!(v > 0) || !(min > 0) || !(max > min)) return el.value;
      return String(1000 * Math.log(v / min) / Math.log(max / min));
    }
    return String(v);
  }

  // Keys other tabs play light here too (N-004); this tab's own keys are
  // already lit locally, so its echo is skipped.
  function onNote(d) {
    if (d.src === tabId || !pianoRemote) return;
    pianoRemote.note(d.src || "?", d.note, d.on);
  }

  // Structure changed in another tab. The saved-scene list is refetched in
  // place; anything that reshapes strips (a source swap, a module added or
  // removed, a scene recalled) is server-rendered, so the tab is told to
  // reload rather than reloaded under the player: a reload would stop any
  // lesson in progress. (The metronome runs in the engine and survives one.)
  function onStale(d) {
    eventGen(d.gen);
    if (d.src === tabId) return; // this tab reloads itself after its own change
    if (d.what === "scenes") return refreshScenes();
    toast("The console was changed in another tab (a source, module or scene). Reload to see it.", "warn");
  }

  function refreshScenes() {
    fetch("/api/scenes").then(function (r) { return r.ok ? r.json() : null; }).then(function (list) {
      var sel = document.getElementById("scene-list");
      if (!list || !sel) return;
      var keep = sel.value;
      while (sel.options.length > 1) sel.remove(1); // option 0 is the "scenes…" prompt
      list.forEach(function (sc) {
        var o = document.createElement("option");
        o.value = sc.name;
        o.textContent = sc.name;
        sel.appendChild(o);
      });
      sel.value = keep;
      if (sel.selectedIndex < 0) sel.selectedIndex = 0;
    }, function () { /* the next change retries; a list is not worth a toast */ });
  }

  // ---- clip latches (N-029) and the top-bar master meter (N-030) ----

  // clipSeen holds each meter's clip count as last seen. Counts come from
  // the server (blocks at full scale, cumulative): the peak in the frame
  // decays too fast to show a short over by the time a frame is built. The
  // first frame is a baseline, so a fresh tab doesn't light for clips from
  // before it opened; after that any growth latches, including growth while
  // the tab was hidden. A count that went down means the server restarted:
  // anything nonzero then is new.
  var clipSeen = null;
  function latchClips(d) {
    var counts = { master: d.masterClips || 0 };
    (d.ch || []).forEach(function (_, i) { counts["ch-" + (i + 1)] = d.clips ? d.clips[i] : 0; });
    (d.grp || []).forEach(function (_, i) { counts["grp-" + (i + 1)] = d.grpClips ? d.grpClips[i] : 0; });
    if (!clipSeen) { clipSeen = counts; return; }
    Object.keys(counts).forEach(function (k) {
      var c = counts[k], seen = clipSeen[k] || 0;
      if (c > seen || (c < seen && c > 0)) setClip(k, true);
      clipSeen[k] = c;
    });
  }

  // setClip lights or clears one meter's clip LED; the master's also drives
  // the lamp on the top-bar meter, so clearing either clears both.
  function setClip(key, on) {
    var v = on ? "1" : "0";
    var m = document.querySelector('.meter[data-meter="' + key + '"]');
    if (m) m.dataset.clip = v;
    if (key === "master" && topMeter) topMeter.dataset.clip = v;
  }

  document.addEventListener("click", function (e) {
    var t = e.target;
    if (!t.closest) return;
    var m = t.closest(".meter[data-meter]");
    if (m) return setClip(m.dataset.meter, false);
    if (t.closest(".top-meter")) setClip("master", false);
  });

  // Top-bar master meter: L and R rows painted from the same frame as the
  // master strip, with the same dB mapping (levelPct) and the same
  // quantize-and-skip write rule as paintMeter.
  var topMeter = document.querySelector(".top-meter");
  var topRows = topMeter ? ["l", "r"].map(function (side) {
    var row = topMeter.querySelector('.tm-row[data-side="' + side + '"]');
    return { rms: row.querySelector(".tm-rms"), peak: row.querySelector(".tm-peak"), r: -1, p: -1 };
  }) : [];
  function paintTopMeter(master) {
    if (!topRows.length || !master) return;
    [[master.pl, master.rl], [master.pr, master.rr]].forEach(function (lv, i) {
      var row = topRows[i];
      var r = Math.round(levelPct(lv[1]) * 2) / 2, p = Math.round(levelPct(lv[0]) * 2) / 2;
      if (r !== row.r) { row.rms.style.width = r + "%"; row.r = r; }
      if (p !== row.p) { row.peak.style.left = "calc(" + p + "% - 2px)"; row.p = p; }
    });
  }

  // Wall clock in the top bar, HH:MM, re-armed for the next minute boundary
  // rather than polled: one timer a minute, always on the minute.
  var topClock = document.getElementById("top-clock");
  function tickClock() {
    var now = new Date();
    var hh = String(now.getHours()).padStart(2, "0"), mm = String(now.getMinutes()).padStart(2, "0");
    topClock.textContent = hh + ":" + mm;
    topClock.setAttribute("datetime", hh + ":" + mm);
    setTimeout(tickClock, 60000 - (now.getSeconds() * 1000 + now.getMilliseconds()) + 20);
  }
  if (topClock) tickClock();

  function onMeters(d) {
    checkGen(d.gen);
    latchClips(d);
    paintTopMeter(d.master);
    metroFrame(d.metro); // absent while the metronome is off

    (d.faults || []).forEach(function (n, i) { markFault(i + 1, n); });
    if (d.masterFaults && faultSeen.master !== d.masterFaults) {
      if (faultSeen.master === undefined) {
        toast("The master bus overflowed and was silenced for a moment. Check for very hot channels.", "error");
      }
      faultSeen.master = d.masterFaults;
    }
    // A failed write ends the take on disk while REC still reads as
    // running. Say so once, while the player can still react.
    if (d.recError && d.recError !== recErrorShown) {
      recErrorShown = d.recError;
      toast("Recording problem: " + d.recError + ". Press REC to stop and keep what was saved.", "error");
    }

    (d.ch || []).forEach(function (m, i) { paintMeter("ch-" + (i + 1), Math.max(m.pl, m.pr), Math.max(m.rl, m.rr)); });
    (d.grp || []).forEach(function (m, i) { paintMeter("grp-" + (i + 1), Math.max(m.pl, m.pr), Math.max(m.rl, m.rr)); });
    if (d.master) paintMeter("master", Math.max(d.master.pl, d.master.pr), Math.max(d.master.rl, d.master.rr));

    var recBtn = document.getElementById("rec-btn");
    var recTime = document.getElementById("rec-time");
    if (recBtn && (recBtn.dataset.on === "1") !== d.recording) setPressed(recBtn, d.recording);
    // While a count-in is pending the readout shows "in N…"; the broadcast
    // (which still says not-recording) must not blank it between beats.
    if (recTime && !recCount) {
      recTime.textContent = d.recording ? d.recSeconds.toFixed(1) + "s" : "";
    }

    // MIDI transport readouts ride the same broadcast (entries align with
    // channel index; null = channel has no player).
    (d.midi || []).forEach(function (mi, i) {
      if (!mi) return;
      var id = i + 1;
      // While the seek bar is held, or just after a seek was sent, the
      // frame's position is the old one: leave the bar and readout showing
      // where the hand put them (N-017).
      if (seekHeld(id)) return;
      var pos = document.querySelector('.midi-pos[data-id="' + id + '"]');
      if (pos) pos.textContent = clock(mi.pos) + " / " + clock(mi.len);
      var bar = document.querySelector('input[data-role="midi-seek"][data-id="' + id + '"]');
      if (bar) paintSeek(bar, mi.pos);
      var play = document.querySelector('button[data-role="midi-play"][data-id="' + id + '"]');
      var pause = document.querySelector('button[data-role="midi-pause"][data-id="' + id + '"]');
      if (play) play.dataset.state = mi.state === "playing" ? "playing" : "";
      if (pause) pause.dataset.state = mi.state === "paused" ? "paused" : "";
    });
  }

  // ---- MIDI song seek bar (N-017) ----
  // Dragging previews the position in the readout; releasing (change)
  // sends one seek. seekUntil[id] holds off meter frames until the seek has
  // had time to drain and come back (a frame is ~80 ms), so the bar doesn't
  // flick back to the old spot in between.
  var seekUntil = {};
  function seekHeld(id) { return Date.now() < (seekUntil[id] || 0); }
  function paintSeek(bar, sec) {
    var len = parseFloat(bar.max) || 0;
    bar.value = String(Math.max(0, Math.min(len, sec)));
    setFill(bar);
    bar.setAttribute("aria-valuetext", clock(sec) + " of " + clock(len));
  }
  document.addEventListener("input", function (e) {
    var bar = e.target;
    if (!bar.dataset || bar.dataset.role !== "midi-seek") return;
    seekUntil[bar.dataset.id] = Date.now() + 60000; // held: until release
    var sec = parseFloat(bar.value);
    paintSeek(bar, sec);
    var pos = document.querySelector('.midi-pos[data-id="' + bar.dataset.id + '"]');
    if (pos) pos.textContent = clock(sec) + " / " + clock(parseFloat(bar.max) || 0);
  });
  document.addEventListener("change", function (e) {
    var bar = e.target;
    if (!bar.dataset || bar.dataset.role !== "midi-seek") return;
    seekUntil[bar.dataset.id] = Date.now() + 400;
    post("/api/channel/" + bar.dataset.id + "/midi", { action: "seek", pos: parseFloat(bar.value) });
  });

  if (!document.hidden) connectMeters();

  // clock formats seconds as m:ss, mirroring the server's initial render.
  function clock(sec) {
    var s = Math.max(0, Math.floor(sec));
    return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
  }
})();
