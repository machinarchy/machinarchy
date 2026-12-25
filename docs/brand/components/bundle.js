/* @ds-bundle: {"format":4,"namespace":"Machinarchy","components":[{"name":"Button"},{"name":"StatusLamp"},{"name":"Flag"},{"name":"CommandPreview"},{"name":"HostRow"},{"name":"ApprovalBanner"},{"name":"Count"},{"name":"Rivet"},{"name":"EmptyState"},{"name":"Spinner"},{"name":"Checkbox"},{"name":"Switch"},{"name":"Field"},{"name":"Select"},{"name":"Table"},{"name":"Chip"},{"name":"Tabs"},{"name":"Segmented"},{"name":"Dialog"},{"name":"Drawer"},{"name":"Popover"},{"name":"Menu"},{"name":"Notice"}]} */
(function () {
  function h() { var R = window.React; return R.createElement.apply(R, arguments); }
  function cx() { return Array.prototype.filter.call(arguments, Boolean).join(' '); }

  function Button(p) {
    var variant = p.variant || 'secondary', size = p.size || 'md';
    var rest = Object.assign({}, p); delete rest.variant; delete rest.size; delete rest.className;
    return h('button', Object.assign({ type: 'button' }, rest, {
      className: cx('mx-btn', variant !== 'secondary' && 'mx-btn-' + variant, size === 'sm' && 'mx-btn-sm', p.className)
    }), p.children);
  }

  var LAMP_WORDS = { ok: 'Healthy', attention: 'Needs you', working: 'Working', danger: 'Unreachable', idle: 'Idle', done: 'Done' };
  function StatusLamp(p) {
    var state = p.state || 'idle';
    return h('span', { className: cx('mx-lamp', 'mx-lamp-' + state), role: 'status' },
      h('span', { className: 'mx-eyes', 'aria-hidden': 'true' }, h('span', { className: 'mx-eye' }), h('span', { className: 'mx-eye' })),
      h('span', null, p.label || LAMP_WORDS[state]));
  }

  function FlagGlyph() {
    return h('svg', { viewBox: '0 0 16 16', 'aria-hidden': 'true' },
      h('line', { x1: 3, y1: 1.5, x2: 3, y2: 15, strokeWidth: 1.8, strokeLinecap: 'round' }),
      h('path', { d: 'M3.8 2 H13 V9.5 L10.5 8.2 L8 9.5 L3.8 9.5 Z' }));
  }
  function Flag(p) {
    return h('span', { className: 'mx-flag' }, h(FlagGlyph), p.children);
  }

  function CommandPreview(p) {
    var args = p.args || [];
    var parts = [h('span', { key: 'p', className: 'mx-cmd-exec' }, 'exec ' + p.program)];
    args.forEach(function (a, i) { parts.push(h('span', { key: 'a' + i, className: 'mx-cmd-arg' }, a)); });
    var tail = ['shell off'];
    if (p.targets != null) tail.push(p.targets + (p.targets === 1 ? ' host' : ' hosts'));
    if (p.timeout) tail.push('timeout ' + p.timeout);
    tail.forEach(function (t, i) {
      parts.push(h('span', { key: 's' + i, className: 'mx-cmd-sep', 'aria-hidden': 'true' }, '·'));
      parts.push(h('span', { key: 't' + i }, t));
    });
    return h('div', { className: 'mx-cmd' }, parts);
  }

  function HostRow(p) {
    return h('div', { className: cx('mx-host', p.flag && 'mx-host-needs'), tabIndex: p.onSelect ? 0 : undefined, onClick: p.onSelect },
      h('span', { className: 'mx-host-name' }, p.name),
      h('span', { className: 'mx-host-addr' }, p.address),
      h('span', { className: 'mx-tag' }, p.transport === 'agent' ? 'Agent' : 'SSH'),
      h('span', { className: 'mx-host-state' }, h(StatusLamp, { state: p.state || 'idle', label: p.stateLabel }), p.flag ? h(Flag, null, p.flag) : null));
  }

  function Pennant() {
    return h('svg', { className: 'mx-banner-pennant', viewBox: '0 0 22 28', 'aria-hidden': 'true' },
      h('path', { d: 'M1 1 H21 V27 L11 21 L1 27 Z', fill: 'var(--attention)' }),
      h('circle', { cx: 11, cy: 11, r: 3.5, fill: 'var(--surface)' }));
  }
  function ApprovalBanner(p) {
    return h('section', { className: 'mx-banner', 'aria-label': 'Waiting for approval' },
      h('div', { className: 'mx-banner-head' }, h(Pennant),
        h('div', null, h('p', { className: 'mx-banner-kicker' }, p.kicker || 'Waiting for you'), h('p', { className: 'mx-banner-title' }, p.title))),
      h('div', { className: 'mx-banner-body' },
        h('p', { className: 'mx-banner-meta' },
          h('span', null, 'Asked by ', h('b', null, p.requester)),
          h('span', null, 'Targets ', h('b', null, p.targets)),
          p.when ? h('span', null, p.when) : null),
        p.command ? h(CommandPreview, p.command) : null,
        h('div', { className: 'mx-banner-actions' },
          h(Button, { variant: 'primary', onClick: p.onApprove }, p.approveLabel || 'Approve run'),
          h(Button, { onClick: p.onReject }, 'Reject'),
          h(Button, { variant: 'link' }, 'View details'))));
  }


  /* ---- Rivet: the mascot, drawn in code so every pose shares one body ---- */
  var GEAR = 'M-1.16 -7.11 L-0.99 -8.95 L0.99 -8.95 L1.16 -7.11 L2.55 -6.74 L3.62 -8.24 L5.33 -7.25 L4.56 -5.57 L5.57 -4.56 L7.25 -5.33 L8.24 -3.62 L6.74 -2.55 L7.11 -1.16 L8.95 -0.99 L8.95 0.99 L7.11 1.16 L6.74 2.55 L8.24 3.62 L7.25 5.33 L5.57 4.56 L4.56 5.57 L5.33 7.25 L3.62 8.24 L2.55 6.74 L1.16 7.11 L0.99 8.95 L-0.99 8.95 L-1.16 7.11 L-2.55 6.74 L-3.62 8.24 L-5.33 7.25 L-4.56 5.57 L-5.57 4.56 L-7.25 5.33 L-8.24 3.62 L-6.74 2.55 L-7.11 1.16 L-8.95 0.99 L-8.95 -0.99 L-7.11 -1.16 L-6.74 -2.55 L-8.24 -3.62 L-7.25 -5.33 L-5.57 -4.56 L-4.56 -5.57 L-5.33 -7.25 L-3.62 -8.24 L-2.55 -6.74 Z';
  // The banner's emblem is the small logo (ADR-109): the M in its gear ring.
  var EMBLEM_RING = 'M91.26 28.50 L93.25 16.26 L106.75 16.26 L108.74 28.50 L117.61 30.07 L123.66 19.24 L136.35 23.86 L134.03 36.04 L141.84 40.55 L151.23 32.45 L161.57 41.13 L155.22 51.78 L161.01 58.69 L172.61 54.28 L179.36 65.98 L169.75 73.82 L172.83 82.29 L185.24 82.12 L187.58 95.41 L175.87 99.49 L175.87 108.51 L187.58 112.59 L185.24 125.88 L172.83 125.71 L169.75 134.18 L179.36 142.02 L172.61 153.72 L161.01 149.31 L155.22 156.22 L161.57 166.87 L151.23 175.55 L141.84 167.45 L134.03 171.96 L136.35 184.14 L123.66 188.76 L117.61 177.93 L108.74 179.50 L106.75 191.74 L93.25 191.74 L91.26 179.50 L82.39 177.93 L76.34 188.76 L63.65 184.14 L65.97 171.96 L58.16 167.45 L48.77 175.55 L38.43 166.87 L44.78 156.22 L38.99 149.31 L27.39 153.72 L20.64 142.02 L30.25 134.18 L27.17 125.71 L14.76 125.88 L12.42 112.59 L24.13 108.51 L24.13 99.49 L12.42 95.41 L14.76 82.12 L27.17 82.29 L30.25 73.82 L20.64 65.98 L27.39 54.28 L38.99 58.69 L44.78 51.78 L38.43 41.13 L48.77 32.45 L58.16 40.55 L65.97 36.04 L63.65 23.86 L76.34 19.24 L82.39 30.07 Z M160.00 104.00 A60.0 60.0 0 1 0 40.00 104.00 A60.0 60.0 0 1 0 160.00 104.00 Z';
  var EMBLEM_M = 'M48.00 190.00 L48.00 14.00 L70.00 14.00 L100.00 88.00 L130.00 14.00 L152.00 14.00 L152.00 190.00 L132.00 190.00 L132.00 72.00 L108.00 134.00 L92.00 134.00 L68.00 72.00 L68.00 190.00 Z';
  // One body and one face for every pose, so he is the same robot everywhere. The
  // colours are tokens, so he fits both themes; the brand's SVG files keep their own.
  function box(x, y, w, hh, r, f, more) { return '<rect x="' + x + '" y="' + y + '" width="' + w + '" height="' + hh + '" rx="' + r + '" fill="var(--' + f + ')"' + (more || '') + '/>'; }
  function dot(x, y, r, f, more) { return '<circle cx="' + x + '" cy="' + y + '" r="' + r + '" fill="var(--' + f + ')"' + (more || '') + '/>'; }
  function ink(d, c, w) { return '<path d="' + d + '" fill="none" stroke="var(--' + c + ')" stroke-width="' + w + '" stroke-linecap="round" stroke-linejoin="round"/>'; }
  function arm(a, b) { return ink('M' + a + ' L' + b, 'iron', 12); }
  function hand(x, y) { return dot(x, y, 7.5, 'line-strong'); }
  var EDGE = ' stroke="var(--line-strong)" stroke-width="2.5"';
  function lens(w) { return ' stroke="var(--steel)" stroke-width="' + w + '"'; }
  function rivetHead(eyes) {
    var dx = eyes === 'aside' ? 3 : 0, e = eyes === 'rest' ? ink('M56 116 q6 4 12 0 M80 116 q6 4 12 0', 'ember', 3)
      : eyes === 'happy' ? ink('M56 117 q6 -8 12 0 M80 117 q6 -8 12 0', 'ember', 3.6)
      : '<g class="mx-rivet-eyes">' + dot(62 + dx, 115, 6, 'ember') + dot(86 + dx, 115, 6, 'ember') +
        '<circle class="mx-rivet-shine" cx="' + (64 + dx) + '" cy="113" r="1.8"/><circle class="mx-rivet-shine" cx="' + (88 + dx) + '" cy="113" r="1.8"/></g>';
    return ink('M74 82 V96', 'line-strong', 4) + dot(74, 80, 5, 'ember', ' class="mx-rivet-tip"') + box(38, 94, 72, 44, 18, 'iron', EDGE) +
      ink('M93 96.6 q9 1.4 12.6 8.4', 'rust', 3) + box(46, 104, 56, 22, 11, 'on-ember') + e + ink('M68 131 q6 3.4 12 0', 'line-strong', 2.6) +
      dot(47, 131, 2.3, 'line-strong') + dot(101, 131, 2.4, 'rust');
  }
  var SHELL = box(44, 132, 60, 62, 16, 'iron', EDGE);
  var BODY = SHELL + box(60, 148, 28, 18, 5, 'on-ember') + dot(68, 157, 3, 'ember') + dot(80, 157, 3, 'ok') + ink('M50 178 q3 8 13 9.5', 'rust', 3);
  var LEGS = box(52, 192, 14, 18, 5, 'iron') + box(82, 192, 14, 18, 5, 'iron');
  var LEFT = arm('46 146', '28 159') + hand(28, 159);
  function flag(cls) {
    return '<g class="' + cls + '"><path d="M140 30 H188 V112 L164 98 L140 112 Z" fill="var(--rust)"/><path d="M140 30 H188 V36 H140 Z" fill="var(--rust-deep)"/>' +
      '<g transform="translate(164,64) scale(0.1) translate(-100,-104)"><path fill="var(--steel)" fill-rule="evenodd" d="' + EMBLEM_RING + '"/>' +
      '<path fill="var(--ember)" stroke="var(--rust)" stroke-width="16" stroke-linejoin="round" paint-order="stroke" d="' + EMBLEM_M + '"/></g></g>';
  }
  var POLE = ink('M140 18 V206', 'steel', 5) + dot(140, 16, 5, 'ember');
  function lamps(x, y) { return box(x, y, 15, 8, 4, 'iron') + dot(x + 4.6, y + 4, 2.1, 'ok') + dot(x + 10.4, y + 4, 2.1, 'ok'); }
  function unit(y) { return box(36, y, 76, 16, 4, 'on-ember', lens(3)) + lamps(43, y + 4) + ink('M82 ' + (y + 8) + ' h22', 'steel', 2.6); }

  var POSES = {
    wave: function () { return LEGS + LEFT + '<g class="mx-rivet-wave">' + arm('102 142', '126 112') + hand(126, 112) + '</g>' + BODY + rivetHead(); },
    banner: function () { return POLE + flag('mx-rivet-flag') + LEGS + LEFT + BODY + arm('104 146', '136 146') + hand(140, 146) + rivetHead(); },
    cheer: function () { return '<g transform="translate(0,-14)">' + POLE + flag('mx-rivet-flag mx-rivet-flag-wave') + '</g>' + LEGS + arm('46 142', '26 120') + hand(26, 120) + BODY + arm('102 142', '136 122') + hand(140, 119) + rivetHead('happy'); },
    rest: function () { return box(26, 176, 96, 40, 3, 'rust-deep') + '<path d="M26 189 H122 M26 202 H122" stroke="var(--on-ember)" stroke-width="2"/>' +
      '<g transform="translate(0,-26)">' + LEFT + arm('102 146', '120 159') + hand(120, 159) + BODY + rivetHead('rest') + '</g>' + box(52, 166, 14, 16, 5, 'iron') + box(82, 166, 14, 16, 5, 'iron') +
      '<g class="mx-rivet-zz" fill="var(--steel)" font-family="Chakra Petch, sans-serif" font-weight="600"><text x="118" y="92" font-size="16">z</text><text x="132" y="74" font-size="22">z</text></g>'; },
    wrench: function () { return LEGS + LEFT + arm('102 143', '122 128') + BODY + '<g transform="rotate(-35 128 120)" fill="var(--steel)"><rect x="124" y="96" width="9" height="50" rx="3"/><path d="M118 82 a14 14 0 1 0 22 0 l-5 9 h-12 z"/></g>' + hand(124, 124) + rivetHead(); },
    server: function () { return LEGS + arm('46 148', '32 170') + arm('102 148', '116 170') + SHELL + unit(160) + unit(177) + hand(34, 177) + hand(114, 177) + rivetHead(); },
    key: function () { return LEGS + LEFT + arm('102 143', '124 128') + BODY + '<g transform="rotate(16 128 120)">' + dot(128, 92, 11, 'on-ember', lens(6)) + ink('M128 105 V142 M128 141 h9 M128 132 h7', 'steel', 6) + '</g>' + hand(126, 126) + rivetHead('aside'); },
    list: function () { return LEGS + LEFT + arm('102 146', '116 152') + BODY + '<g transform="rotate(7 133 130)">' + box(114, 100, 40, 54, 5, 'on-ember', lens(3.5)) + box(126, 95, 16, 9, 3, 'steel') +
      ink('M121 114.5 l2.6 2.6 4.6 -5 M121 127.5 l2.6 2.6 4.6 -5', 'ok', 2.8) + ink('M134 115 h12 M134 128 h12 M122 141 h5 M134 141 h8', 'steel', 2.8) + '</g>' + hand(117, 151) + rivetHead('aside'); },
    clock: function () { return LEGS + LEFT + arm('102 144', '122 140') + BODY + dot(133, 122, 20, 'on-ember', lens(5)) + ink('M133 110 V122 L141 127', 'ember', 3.6) + ink('M133 105.5 v1 M133 137.5 v1 M116.5 122 h1 M148.5 122 h1', 'steel', 2.6) + hand(121, 143) + rivetHead('aside'); },
    look: function () { return LEGS + LEFT + arm('102 148', '118 150') + BODY + rivetHead() + ink('M104 130 L117 146', 'steel', 7) + dot(90, 115, 18, 'on-ember', lens(5)) + dot(90, 115, 10, 'ember') + '<circle class="mx-rivet-shine" cx="93.5" cy="111.5" r="3"/>' + hand(118, 148); }
  };
  var POSE_WORDS = { wave: 'Rivet waving', banner: 'Rivet holding the Machinarchy banner', cheer: 'Rivet raising the banner', rest: 'Rivet resting on a crate', wrench: 'Rivet holding a wrench',
    server: 'Rivet carrying a server', key: 'Rivet holding a key', list: 'Rivet holding a checklist', clock: 'Rivet holding a clock', look: 'Rivet looking through a magnifier' };

  // Each pose is framed tightly, so `size` is the size of the drawing, not of empty space
  var VIEW = { wave: [14, 70, 130, 146], banner: [10, 4, 186, 212], cheer: [10, -8, 186, 224], rest: [14, 46, 140, 172], wrench: [14, 70, 140, 146], server: [14, 70, 120, 146],
    key: [14, 70, 140, 146], list: [14, 70, 148, 146], clock: [14, 70, 146, 146], look: [14, 70, 130, 146] };
  function Rivet(p) {
    var pose = POSES[p.pose] ? p.pose : 'wave', size = Number(p.size) || 120;
    var vb = VIEW[pose];
    return h('span', { className: cx('mx-rivet', 'mx-rivet-is-' + pose), role: 'img', 'aria-label': p.label || POSE_WORDS[pose],
      style: { width: size, height: Math.round(size * vb[3] / vb[2]) },
      dangerouslySetInnerHTML: { __html: '<svg viewBox="' + vb.join(' ') + '" width="100%" height="100%" aria-hidden="true">' + POSES[pose]() + '</svg>' } });
  }

  function EmptyState(p) {
    return h('div', { className: 'mx-empty' },
      h(Rivet, { pose: p.pose || 'wave', size: Number(p.size) || 112 }),
      h('div', { className: 'mx-empty-title' }, p.title),
      p.children ? h('div', { className: 'mx-empty-text' }, p.children) : null,
      p.action ? h('div', { className: 'mx-empty-action' }, p.action) : null);
  }

  /* ---- Spinner: two gears turning in tandem ---- */
  function Spinner(p) {
    var size = p.size === 'sm' ? 16 : p.size === 'lg' ? 40 : 24;
    var svg = '<svg viewBox="0 0 40 40" width="' + size + '" height="' + size + '" aria-hidden="true">' +
      '<g transform="translate(15 16) scale(1.35)"><path class="mx-gear-a" d="' + GEAR + '" fill="currentColor"/></g>' +
      '<g transform="translate(28.6 27.4) scale(.95)"><path class="mx-gear-b" d="' + GEAR + '" fill="var(--ember)"/></g>' +
      '<circle cx="15" cy="16" r="3" fill="var(--ground)"/><circle cx="28.6" cy="27.4" r="2.2" fill="var(--ground)"/></svg>';
    return h('span', { className: 'mx-spinner', role: 'status' },
      h('span', { className: 'mx-spinner-gears', dangerouslySetInnerHTML: { __html: svg } }),
      p.label ? h('span', null, p.label) : h('span', { className: 'mx-sr' }, 'Loading'));
  }

  function Count(p) { return h('span', { className: cx('mx-count', p.tone === 'attention' && 'mx-count-attention') }, p.children); }

  /* ---- Everyday controls ---- */
  function without(p, names) { var o = Object.assign({}, p); names.forEach(function (n) { delete o[n]; }); return o; }
  function glyph(d) { return h('svg', { viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', strokeWidth: 2, strokeLinecap: 'round', strokeLinejoin: 'round', 'aria-hidden': 'true' }, h('path', { d: d })); }
  function Close(p) { return h('button', { type: 'button', className: 'mx-close', 'aria-label': 'Close', onClick: p.onClick }, glyph('M6 6l12 12M18 6L6 18')); }
  function told(fn) { return fn ? function (e) { fn(e.target.checked); } : undefined; }

  function Checkbox(p) {
    var some = !!p.indeterminate, rest = without(p, ['indeterminate', 'label', 'onChange', 'className']);
    if (p.checked !== undefined && !p.onChange) rest.readOnly = true;
    return h('label', { className: cx('mx-check', p.disabled && 'mx-off', p.className) },
      h('input', Object.assign(rest, { type: 'checkbox', className: cx('mx-check-box', some && 'mx-check-some'), 'aria-checked': some ? 'mixed' : undefined,
        ref: function (el) { if (el) el.indeterminate = some; }, onChange: told(p.onChange) })),
      p.label ? h('span', null, p.label) : null);
  }

  function Switch(p) {
    var rest = without(p, ['label', 'hint', 'onChange', 'className']);
    if (p.checked !== undefined && !p.onChange) rest.readOnly = true;
    return h('label', { className: cx('mx-switch', p.disabled && 'mx-off', p.className) },
      h('span', { className: 'mx-switch-words' }, h('span', null, p.label), p.hint ? h('span', { className: 'mx-hint' }, p.hint) : null),
      h('input', Object.assign(rest, { type: 'checkbox', role: 'switch', className: 'mx-switch-track', onChange: told(p.onChange) })));
  }

  function wrapField(p, id, control) {
    return h('div', { className: cx('mx-field', p.className) },
      h('label', { className: 'mx-field-label', htmlFor: id }, p.label), control,
      p.error ? h('span', { className: 'mx-error', id: id + '-note' }, p.error) : p.hint ? h('span', { className: 'mx-hint', id: id + '-note' }, p.hint) : null);
  }
  function Field(p) {
    var own = window.React.useId(), id = p.id || own;
    return wrapField(p, id, h('input', Object.assign({ type: 'text' }, without(p, ['label', 'hint', 'error', 'mono', 'className']), {
      id: id, className: cx('mx-input', p.mono && 'mx-input-mono', p.error && 'mx-input-bad'),
      'aria-invalid': p.error ? 'true' : undefined, 'aria-describedby': p.error || p.hint ? id + '-note' : undefined })));
  }
  function Select(p) {
    var own = window.React.useId(), id = p.id || own;
    return wrapField(p, id, h('span', { className: 'mx-select' },
      h('select', Object.assign({}, without(p, ['label', 'hint', 'error', 'mono', 'options', 'className']), {
        id: id, className: cx('mx-input', p.mono && 'mx-input-mono', p.error && 'mx-input-bad'), 'aria-describedby': p.error || p.hint ? id + '-note' : undefined }),
        (p.options || []).map(function (o) { return h('option', { key: o.value, value: o.value }, o.label); })),
      glyph('M6 9l6 6 6-6')));
  }

  function Table(p) {
    var rows = p.rows || [], picked = p.selected || [], ids = p.allIds || rows.map(function (r) { return r.id; });
    var on = ids.filter(function (i) { return picked.indexOf(i) >= 0; }).length, pick = p.onSelect;
    return h('div', null, h('table', { className: 'mx-table', 'aria-label': p.label },
      h('thead', null, h('tr', null,
        pick ? h('th', { scope: 'col', className: 'mx-table-pick' }, h(Checkbox, { 'aria-label': 'Select all ' + ids.length, checked: on > 0 && on === ids.length, indeterminate: on > 0 && on < ids.length,
          onChange: function () { pick(on === ids.length ? [] : ids.slice()); } })) : null,
        p.columns.map(function (c) { return h('th', { key: c.key, scope: 'col', style: c.width ? { width: c.width } : undefined }, c.label); }))),
      h('tbody', null, rows.map(function (r) {
        var isOn = picked.indexOf(r.id) >= 0;
        return h('tr', { key: r.id, className: cx(isOn && 'mx-picked', r.needs && 'mx-needs') || undefined },
          pick ? h('td', { className: 'mx-table-pick' }, h(Checkbox, { 'aria-label': 'Select ' + r.id, checked: isOn,
            onChange: function () { pick(isOn ? picked.filter(function (i) { return i !== r.id; }) : picked.concat(r.id)); } })) : null,
          p.columns.map(function (c, n) { return h(n ? 'td' : 'th', { key: c.key, scope: n ? undefined : 'row' }, r[c.key]); }));
      }))), p.foot ? h('div', { className: 'mx-table-foot' }, p.foot) : null);
  }

  function Chip(p) {
    return h('button', Object.assign({ type: 'button' }, without(p, ['on', 'count', 'tone', 'className', 'children']), { className: cx('mx-chip', p.className), 'aria-pressed': p.on ? 'true' : 'false' }),
      p.children, p.count != null ? h(Count, { tone: p.tone }, p.count) : null);
  }

  function Tabs(p) {
    var items = p.items || [], change = p.onChange || function () {};
    function key(e) {
      var step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0; if (!step) return;
      var now = items.findIndex(function (i) { return i.id === p.value; }), next = (now + step + items.length) % items.length;
      e.preventDefault(); change(items[next].id); e.currentTarget.children[next].focus();
    }
    return h('div', { className: 'mx-tabs', role: 'tablist', 'aria-label': p.label, onKeyDown: key }, items.map(function (i) {
      var on = i.id === p.value;
      return h('button', { key: i.id, type: 'button', role: 'tab', className: 'mx-tab', 'aria-selected': on ? 'true' : 'false', tabIndex: on ? 0 : -1, onClick: function () { change(i.id); } },
        i.label, i.count != null ? h(Count, { tone: i.tone }, i.count) : null);
    }));
  }

  function Segmented(p) {
    var name = window.React.useId();
    return h('div', { className: 'mx-seg', role: 'radiogroup', 'aria-label': p.label }, (p.options || []).map(function (o) {
      return h('label', { key: o.value, className: 'mx-seg-item' },
        h('input', { type: 'radio', name: name, value: o.value, checked: o.value === p.value, onChange: function () { if (p.onChange) p.onChange(o.value); } }), h('span', null, o.label));
    }));
  }

  function panel(kind, p) {
    var id = window.React.useId();
    return h('div', { className: 'mx-float ' + kind, role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': id },
      h('div', { className: 'mx-float-head' }, h('h2', { className: 'mx-float-title', id: id }, p.title), h(Close, { onClick: p.onClose })),
      h('div', { className: 'mx-float-body' }, p.children),
      p.actions ? h('div', { className: 'mx-float-foot' }, p.aside || h('span'), p.actions) : null);
  }
  function Dialog(p) { return panel('mx-dialog', p); }
  function Drawer(p) { return panel('mx-drawer', p); }

  function Popover(p) {
    return h('div', { className: 'mx-float mx-popover', role: 'dialog', 'aria-label': p.title },
      h('div', { className: 'mx-popover-title' }, p.title), p.children ? h('div', { className: 'mx-hint' }, p.children) : null,
      p.next ? h('div', null, h('b', { style: { fontWeight: 600 } }, 'Next: '), p.next) : null,
      p.actions ? h('div', { className: 'mx-popover-actions' }, p.actions) : null);
  }

  function MenuItem(p) {
    var rest = without(p, ['icon', 'children', 'className']);
    return h(p.href ? 'a' : 'button', Object.assign(p.href ? {} : { type: 'button' }, rest, { className: cx('mx-menu-item', p.className) }), p.icon ? glyph(p.icon) : null, h('span', null, p.children));
  }
  function MenuGroup(p) { return h('div', { className: 'mx-menu-group' }, p.children); }
  function Menu(p) {
    return h('div', { className: 'mx-float mx-menu', role: 'region', 'aria-label': p.label },
      p.name ? h('div', { className: 'mx-menu-head' }, h('span', { className: 'mx-menu-avatar', 'aria-hidden': 'true' }, String(p.name).charAt(0).toUpperCase()),
        h('div', { style: { minWidth: 0 } }, h('div', { style: { fontSize: 14, lineHeight: '20px', fontWeight: 600 } }, p.name), p.detail ? h('div', { className: 'mx-hint' }, p.detail) : null)) : null,
      p.children);
  }

  function Notice(p) {
    var state = p.state || 'ok';
    return h('div', { className: 'mx-float mx-notice', role: state === 'danger' ? 'alert' : 'status' },
      h('span', { className: cx('mx-lamp', 'mx-lamp-' + state), 'aria-hidden': 'true' }, h('span', { className: 'mx-eyes' }, h('span', { className: 'mx-eye' }), h('span', { className: 'mx-eye' }))),
      h('div', { className: 'mx-notice-words' }, h('span', { className: 'mx-notice-title' }, p.title), p.children ? h('span', null, p.children) : null,
        p.action ? h('span', { className: 'mx-notice-action' }, p.action) : null),
      h(Close, { onClick: p.onClose }));
  }

  window.Machinarchy = Object.assign(window.Machinarchy || {}, {
    Rivet: Rivet, EmptyState: EmptyState, Spinner: Spinner, Count: Count, Button: Button, StatusLamp: StatusLamp, Flag: Flag, CommandPreview: CommandPreview, HostRow: HostRow, ApprovalBanner: ApprovalBanner,
    Checkbox: Checkbox, Switch: Switch, Field: Field, Select: Select, Table: Table, Chip: Chip, Tabs: Tabs, Segmented: Segmented, Dialog: Dialog, Drawer: Drawer, Popover: Popover, Menu: Menu, Notice: Notice, MenuGroup: MenuGroup, MenuItem: MenuItem
  });
})();
