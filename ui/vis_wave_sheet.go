package ui

// Wave Sheet: 3D glowing wireframe surface of spectrum history lines that
// bends, twists, and morphs through 8 forms (sheet, tube, ribbon, fan, cone,
// saddle, globe, ring), inspired by SoundSpectrum WhiteCap.

const (
	wsLines        = 48
	wsPoints       = 48
	wsPush         = float32(1.0 / 30.0)
	wsSpan         = float32(wsLines) * wsPush
	wsForms        = 8
	wsBeatsPerForm = 16
	wsFormTime     = float32(20.0)
	wsMorphTime    = float32(3.0)
	wsFlareGap     = float32(1.0 / 3.0)
	wsBeatGap      = float32(0.25)

	wsEye       = float32(3.0)
	wsNear      = float32(0.3)
	wsSpectrumK = float32(0.55)
	wsLift      = float32(0.35)
	wsFlareLift = float32(0.18)
	wsKnee      = float32(0.7)
	wsRoom      = float32(0.45)
	wsSpring    = float32(150.0)
	wsDamp      = float32(11.0)
	wsStep      = float32(1.0 / 120.0)
	wsBaseRise  = float32(0.5)
	wsBaseFall  = float32(4.0)
	wsFlareFall = float32(15.0)
	wsGlintFall = float32(5.0)

	wsFormSheet  uint8 = 0
	wsFormTube   uint8 = 1
	wsFormRibbon uint8 = 2
	wsFormFan    uint8 = 3
	wsFormCone   uint8 = 4
	wsFormSaddle uint8 = 5
	wsFormGlobe  uint8 = 6
	wsFormRing   uint8 = 7

	wsLightOrder uint8 = 8

	wsSpinNone uint8 = 0
	wsSpinUp   uint8 = 1
	wsSpinAxis uint8 = 2

	wsStrokeHistory uint8 = 0
	wsStrokeNewest  uint8 = 1
	wsStrokeAcross  uint8 = 2

	wsFlareNew  = float32(0.5)
	wsFlareHot  = float32(0.6)
	wsFlareWarm = float32(0.3)
	wsActFull   = float32(0.45)
	wsActHalf   = float32(0.25)
	wsHueFull   = float32(0.5)
	wsHueDim    = float32(0.17)
	wsHueFade   = float32(0.05)
	wsMeshMid   = float32(0.45)
	wsMeshDim   = float32(0.15)
)

var wsCrossPoints = [6]int{4, 12, 20, 27, 35, 43}

var wsPalettes = [8][3]uint8{
	{mvInkCyan, mvInkBlue, mvInkMagenta},
	{mvInkYellow, mvInkOrange, mvInkRed},
	{mvInkGreen, mvInkCyan, mvInkBlue},
	{mvInkMagenta, mvInkRed, mvInkOrange},
	{mvInkCyan, mvInkMagenta, mvInkBlue},
	{mvInkOrange, mvInkMagenta, mvInkBlue},
	{mvInkYellow, mvInkGreen, mvInkCyan},
	{mvInkBlue, mvInkMagenta, mvInkRed},
}

func wsPalette(hues uint8) [3]uint8 {
	p := wsPalettes[hues&7]
	if hues&wsLightOrder != 0 && (p[0] == mvInkYellow || p[0] == mvInkOrange) {
		return [3]uint8{p[2], p[1], p[0]}
	}
	return p
}

type wsView struct {
	pitch      float32
	pitchSwing float32
	yaw        float32
	yawSwing   float32
	roll       float32
	spin       uint8
	size       float32
	rise       float32
	shift      float32
}

var wsViews = [wsForms]wsView{
	{pitch: 0.34, pitchSwing: 0.1, yaw: 0.0, yawSwing: 0.4, roll: 0.05, spin: wsSpinNone, size: 0.88, rise: 0.06, shift: 0.0},
	{pitch: 0.0, pitchSwing: 0.12, yaw: 0.0, yawSwing: 0.22, roll: 0.0, spin: wsSpinAxis, size: 0.85, rise: 0.02, shift: -2.2},
	{pitch: 0.25, pitchSwing: 0.2, yaw: 0.0, yawSwing: 0.35, roll: 0.1, spin: wsSpinNone, size: 0.85, rise: 0.05, shift: 0.0},
	{pitch: 0.5, pitchSwing: 0.15, yaw: 0.0, yawSwing: 0.0, roll: 0.1, spin: wsSpinUp, size: 0.9, rise: 0.08, shift: 0.0},
	{pitch: 0.55, pitchSwing: 0.12, yaw: 0.0, yawSwing: 0.0, roll: 0.1, spin: wsSpinUp, size: 0.85, rise: 0.06, shift: 0.0},
	{pitch: 0.55, pitchSwing: 0.12, yaw: 0.75, yawSwing: 0.3, roll: 0.08, spin: wsSpinNone, size: 0.72, rise: 0.04, shift: 0.0},
	{pitch: 0.25, pitchSwing: 0.2, yaw: 0.0, yawSwing: 0.0, roll: 0.1, spin: wsSpinUp, size: 0.85, rise: 0.02, shift: 0.0},
	{pitch: 0.6, pitchSwing: 0.2, yaw: 0.0, yawSwing: 0.0, roll: 0.12, spin: wsSpinUp, size: 0.85, rise: 0.08, shift: 0.0},
}

type wsVec3 [3]float32
type wsMat [3][3]float32

func wsMul(a, b wsMat) wsMat {
	var m wsMat
	for r := range 3 {
		for c := range 3 {
			m[r][c] = a[r][0]*b[0][c] + a[r][1]*b[1][c] + a[r][2]*b[2][c]
		}
	}
	return m
}

func wsApply(m wsMat, p wsVec3) wsVec3 {
	return wsVec3{
		m[0][0]*p[0] + m[0][1]*p[1] + m[0][2]*p[2],
		m[1][0]*p[0] + m[1][1]*p[1] + m[1][2]*p[2],
		m[2][0]*p[0] + m[2][1]*p[1] + m[2][2]*p[2],
	}
}

func wsRotX(t float32) wsMat {
	c, s := mvCos(t), mvSin(t)
	return wsMat{{1, 0, 0}, {0, c, s}, {0, -s, c}}
}

func wsRotY(t float32) wsMat {
	c, s := mvCos(t), mvSin(t)
	return wsMat{{c, 0, s}, {0, 1, 0}, {-s, 0, c}}
}

func wsRotZ(t float32) wsMat {
	c, s := mvCos(t), mvSin(t)
	return wsMat{{c, -s, 0}, {s, c, 0}, {0, 0, 1}}
}

func wsWrap(phase, step float32) float32 {
	p := phase + step
	return p - mvTau*mvFloor(p/mvTau)
}

type wsForm struct {
	kind  uint8
	turns float32
	bend  float32
	way   float32
	tilt  float32
}

func wsNewForm(kind uint8, seed uint32) wsForm {
	side := func(bit uint32) float32 {
		if seed&bit == 0 {
			return 1
		}
		return -1
	}
	return wsForm{
		kind:  kind,
		turns: 0.75 + 0.75*mvUnit(seed^0x71),
		bend:  side(0x10) * (0.6 + 0.4*mvUnit(seed^0x72)),
		way:   side(0x20),
		tilt:  2.0*mvUnit(seed^0x73) - 1.0,
	}
}

func (f wsForm) place(j int, age, h, base, spin float32) wsVec3 {
	s := float32(j) / float32(wsPoints-1)
	u := 2.0*s - 1.0
	theta := mvTau * (float32(j) + 0.5) / float32(wsPoints)
	lift := h - base
	switch f.kind {
	case wsFormTube:
		r := 0.28 + 0.12*lift
		t := theta + 0.25*mvTau + f.way*0.35*mvTau*age
		return wsVec3{r * mvCos(t), r * mvSin(t), 6.0 * age}
	case wsFormRibbon:
		phi := f.way * (mvTau*f.turns*age + spin)
		c, sn := mvCos(phi), mvSin(phi)
		w, n := 0.5*u, 0.38*lift
		return wsVec3{1.5 - 3.0*age, w*c - n*sn + 0.2*lift, w*sn + n*c}
	case wsFormFan:
		t := f.way * 0.9 * mvTau * age
		rho := 0.15 + s
		return wsVec3{rho * mvCos(t), 0.5*lift - 0.15, rho * mvSin(t)}
	case wsFormCone:
		r := 0.1 + 0.95*age
		return wsVec3{r * mvCos(theta), 0.45 - 0.85*age + 0.4*lift, r * mvSin(theta)}
	case wsFormSaddle:
		d := 2.0*age - 1.0
		return wsVec3{u, 0.5*f.bend*(u*u-d*d) + 0.4*lift - 0.1, 0.25 + d}
	case wsFormGlobe:
		lam := f.way * 0.9 * mvTau * age
		phi := 0.46 * mvTau * (s - 0.5)
		r := 0.75 + 0.3*lift
		return wsVec3{r * mvCos(phi) * mvCos(lam), r * mvSin(phi), r * mvCos(phi) * mvSin(lam)}
	case wsFormRing:
		al := f.way * 0.92 * mvTau * age
		k := float32(1.5)
		if f.turns < 1.1 {
			k = 0.5
		}
		be := al * k
		w, n := 0.36*u, 0.3*lift
		r := 0.82 + w*mvCos(be) - n*mvSin(be)
		return wsVec3{r * mvCos(al), w*mvSin(be) + n*mvCos(be), r * mvSin(al)}
	default:
		return wsVec3{1.25 * u, 0.45*lift - 0.12 + 0.2*mvAbs(f.bend)*u*u, -0.85 + 2.95*age*(0.6+0.4*age)}
	}
}

type wsLine struct {
	h     [wsPoints]float32
	flare float32
	hues  uint8
	seq   uint32
}

type wsStage struct {
	cx   float32
	cy   float32
	unit float32
}

func wsComputeStage(cols, rows int) wsStage {
	w, h := float32(cols), float32(rows)
	unit := w * 0.28
	if h*0.42 < unit {
		unit = h * 0.42
	}
	return wsStage{cx: w * 0.5, cy: h * 0.5, unit: unit}
}

func wsOrderOf(seed uint32) [wsForms]uint8 {
	order := [wsForms]uint8{0, 1, 2, 3, 4, 5, 6, 7}
	for i := wsForms - 1; i >= 1; i-- {
		j := int(mvHash2(seed^0x0de4, uint32(i)) % uint32(i+1))
		order[i], order[j] = order[j], order[i]
	}
	return order
}

func wsHuesOf(seed uint32) uint8 {
	return uint8(mvHash(seed^0x5a5a) % uint32(len(wsPalettes)))
}

func wsCyclesOf(seed uint32) [3]float32 {
	return [3]float32{
		1.0 + float32((seed>>3)&1),
		3.0 + float32((seed>>4)&1),
		7.0 + 2.0*float32((seed>>5)&1),
	}
}

func wsMean(in *musicVisInput, from, to float32) float32 {
	var sum float32
	for k := range 6 {
		sum += in.levelAt(from + (to-from)*(float32(k)+0.5)/6.0)
	}
	return sum / 6.0
}

func wsSpectrum(in *musicVisInput, x float32) float32 {
	n := in.bands
	if n <= 0 {
		return 0
	}
	at := mvClamp(x, 0, 1) * float32(n-1)
	i := int(mvFloor(at))
	if i >= n {
		i = n - 1
	}
	next := i + 1
	if next >= n {
		next = n - 1
	}
	return mvMix(in.levels[i], in.levels[next], at-float32(i))
}

func wsBandOf(j int) float32 {
	t := mvAbs(2.0*(float32(j)+0.5)/float32(wsPoints) - 1.0)
	return t * (0.35 + 0.65*t)
}

func wsEase(rate, dt float32) float32 {
	x := rate * dt
	return 1.0 - 1.0/(1.0+x*(1.0+x*(0.5+x/6.0)))
}

func wsFollow(val *float32, target, dt, fall float32) {
	if target > *val {
		*val += (target - *val) * wsEase(30.0, dt)
	} else {
		next := *val - fall*dt
		if next < target {
			next = target
		}
		*val = next
	}
}

func wsSoft(h float32) float32 {
	over := mvAbs(h) - wsKnee
	if over <= 0 {
		return h
	}
	limited := wsKnee + over/(1.0+over/wsRoom)
	if h < 0 {
		return -limited
	}
	return limited
}

func wsRank(cell uint8) uint8 {
	switch cell {
	case mvInkGround:
		return 0
	case mvInkDim, mvInkFGDim:
		return 1
	case mvInkMid:
		return 2
	case mvInkLit:
		return 3
	case mvInkHover:
		return 4
	case mvInkFG:
		return 5
	case mvInkCrest:
		return 6
	default:
		if cell >= mvInkRedDim {
			return 1
		}
		return 3
	}
}

func wsIsDimHue(cell uint8) bool {
	return cell >= mvInkRedDim && cell <= mvInkMagentaDim
}

type wsPen struct {
	kind   uint8
	hue    uint8
	energy float32
	flare  float32
	act    float32
	odd    bool
}

func (p wsPen) ink(count int, z float32) uint8 {
	v := p.energy * mvClamp(1.2-0.22*z, 0.6, 1.4)
	switch p.kind {
	case wsStrokeNewest:
		if p.flare > wsFlareNew {
			return mvInkCrest
		}
		if p.act > wsActFull || (p.act > wsActHalf && count%2 == 0) {
			return mvInkFG
		}
		return mvInkLit
	case wsStrokeAcross:
		if v >= wsMeshMid {
			return mvInkMid
		}
		if v >= wsMeshDim && count%2 == 0 {
			return mvInkDim
		}
		return mvInkGround
	default:
		if p.flare > wsFlareHot {
			return mvInkCrest
		}
		if p.flare > wsFlareWarm {
			return mvInkHover
		}
		if v >= wsHueFull {
			return p.hue
		}
		if v >= wsHueDim || (v >= wsHueFade && !p.odd) {
			return mvInkDimOf(p.hue)
		}
		return mvInkGround
	}
}

func (p wsPen) glow() uint8 {
	switch p.kind {
	case wsStrokeNewest:
		if p.flare > wsFlareNew {
			return mvInkHover
		}
		if p.act > wsActFull {
			return mvInkFGDim
		}
		return mvInkDim
	case wsStrokeHistory:
		if p.flare > wsFlareHot {
			return mvInkMid
		}
		if p.flare > wsFlareWarm {
			return mvInkDim
		}
	}
	return mvInkGround
}

type wsBrush struct {
	lastCol int
	lastRow int
	count   int
}

func wsNewBrush() wsBrush {
	return wsBrush{lastCol: -1 << 30, lastRow: -1 << 30}
}

func wsPlot(canvas *musicVisCanvas, col, row int, newInk uint8, size int, kind uint8) {
	if newInk == mvInkGround {
		return
	}
	for r := row; r < row+size; r++ {
		for c := col; c < col+size; c++ {
			old := canvas.get(c, r)
			if kind == wsStrokeAcross {
				if old == mvInkGround {
					canvas.set(c, r, newInk)
				}
			} else if size == 1 && wsIsDimHue(old) && wsIsDimHue(newInk) {
				canvas.set(c, r, newInk-8)
			} else if wsRank(newInk) >= wsRank(old) {
				canvas.set(c, r, newInk)
			}
		}
	}
}

func wsWalk(cols, rows int, a, b wsVec3, visit func(col, row int, z float32)) {
	if a[2]+wsEye < wsNear || b[2]+wsEye < wsNear {
		return
	}
	w, h := float32(cols), float32(rows)
	dx, dy := b[0]-a[0], b[1]-a[1]
	t0, t1 := float32(0), float32(1)
	clips := [4][2]float32{
		{-dx, a[0] + 1.0},
		{dx, w + 1.0 - a[0]},
		{-dy, a[1] + 1.0},
		{dy, h + 1.0 - a[1]},
	}
	for _, cl := range clips {
		p, q := cl[0], cl[1]
		if mvAbs(p) < 1e-9 {
			if q < 0 {
				return
			}
		} else {
			r := q / p
			if p < 0 {
				if r > t0 {
					t0 = r
				}
			} else if r < t1 {
				t1 = r
			}
		}
	}
	if t0 > t1 {
		return
	}
	x0, y0 := a[0]+dx*t0, a[1]+dy*t0
	x1, y1 := a[0]+dx*t1, a[1]+dy*t1
	span := mvAbs(x1 - x0)
	if ay := mvAbs(y1 - y0); ay > span {
		span = ay
	}
	steps := min(int(span)+1, 8192)
	invSteps := float32(1) / float32(steps)
	for i := 0; i <= steps; i++ {
		t := float32(i) * invSteps
		visit(int(mvFloor(mvMix(x0, x1, t))), int(mvFloor(mvMix(y0, y1, t))), mvMix(a[2], b[2], mvMix(t0, t1, t)))
	}
}

func wsStroke(canvas *musicVisCanvas, a, b wsVec3, pen wsPen, size int, brush *wsBrush) {
	wsWalk(canvas.cols, canvas.rows, a, b, func(col, row int, z float32) {
		if col == brush.lastCol && row == brush.lastRow {
			return
		}
		brush.lastCol, brush.lastRow = col, row
		brush.count++
		wsPlot(canvas, col, row, pen.ink(brush.count, z), size, pen.kind)
	})
}

func wsHalo(canvas *musicVisCanvas, a, b wsVec3, glow uint8, size int) {
	wsWalk(canvas.cols, canvas.rows, a, b, func(col, row int, _ float32) {
		for k := range size {
			if canvas.get(col+k, row-1) == mvInkGround {
				canvas.set(col+k, row-1, glow)
			}
			if canvas.get(col+k, row+size) == mvInkGround {
				canvas.set(col+k, row+size, glow)
			}
			if canvas.get(col-1, row+k) == mvInkGround {
				canvas.set(col-1, row+k, glow)
			}
			if canvas.get(col+size, row+k) == mvInkGround {
				canvas.set(col+size, row+k, glow)
			}
		}
	})
}

type wsLens struct {
	from  wsMat
	to    wsMat
	t     float32
	size  float32
	rise  float32
	shift float32
	cx    float32
	cy    float32
	focal float32
}

func (l wsLens) screen(a, b wsVec3) wsVec3 {
	var p wsVec3
	if l.t >= 1.0 {
		p = wsApply(l.to, b)
	} else if l.t <= 0.0 {
		p = wsApply(l.from, a)
	} else {
		pa := wsApply(l.from, a)
		pb := wsApply(l.to, b)
		p = wsVec3{mvMix(pa[0], pb[0], l.t), mvMix(pa[1], pb[1], l.t), mvMix(pa[2], pb[2], l.t)}
	}
	x, y, z := p[0]*l.size, p[1]*l.size+l.rise, (p[2]+l.shift)*l.size
	depth := z + wsEye
	if depth < wsNear*0.5 {
		depth = wsNear * 0.5
	}
	return wsVec3{l.cx + l.focal*x/depth, l.cy - l.focal*y/depth, z}
}

type waveSheetEngine struct {
	ring       [wsLines]wsLine
	head       int
	since      float32
	seq        uint32
	live       wsLine
	last       wsLine
	base       float32
	bass       float32
	mids       float32
	treble     float32
	loud       float32
	act        float32
	push       float32
	rate       float32
	carry      float32
	flare      float32
	sinceFlare float32
	glint      float32
	held       float32
	sinceBeat  float32
	waves      [4]float32
	breath     float32
	swing      [3]float32
	spin       float32
	order      [wsForms]uint8
	at         int
	from       wsForm
	to         wsForm
	morph      float32
	beats      uint32
	onForm     float32
	seed       uint32
	hues       uint8
	cycles     [3]float32
	started    bool
	light      bool
	points     [wsLines + 1][wsPoints]wsVec3
}

func newWaveSheetEngine() *waveSheetEngine {
	e := &waveSheetEngine{
		sinceFlare: 10.0,
		sinceBeat:  10.0,
		waves:      [4]float32{0.0, 1.3, 2.6, 0.7},
		order:      [wsForms]uint8{0, 1, 2, 3, 4, 5, 6, 7},
		morph:      1.0,
		cycles:     [3]float32{1.0, 3.0, 7.0},
	}
	first := wsNewForm(wsFormSheet, 0)
	e.from, e.to = first, first
	return e
}

func (e *waveSheetEngine) resize(_, _ int) {}

func (e *waveSheetEngine) line(n int) *wsLine {
	if n == 0 {
		return &e.live
	}
	return &e.ring[(e.head+n-1)%wsLines]
}

func (e *waveSheetEngine) age(n int) float32 {
	if n == 0 {
		return 0
	}
	return mvClamp((e.since+float32(n-1)*wsPush)/wsSpan, 0, 1)
}

func (e *waveSheetEngine) tint() uint8 {
	if e.light {
		return e.hues | wsLightOrder
	}
	return e.hues
}

func (e *waveSheetEngine) begin(seed uint32) {
	e.seed = seed
	e.hues = wsHuesOf(seed)
	e.order = wsOrderOf(seed)
	e.cycles = wsCyclesOf(seed)
	e.at = 0
	first := wsNewForm(e.order[0], seed)
	e.from, e.to, e.morph = first, first, 1.0
	e.beats, e.onForm = 0, 0
	tint := e.tint()
	for k := range wsLines {
		e.ring[k].hues = tint
		e.ring[k].seq = uint32(wsLines - k)
	}
	e.seq = wsLines + 1
	e.live.hues = tint
	e.last.hues = tint
	e.spin = mvTau * mvUnit(seed^0x5b)
	e.started = true
}

func (e *waveSheetEngine) goTo(to wsForm) {
	e.from, e.to, e.morph = e.to, to, 0.0
	e.beats, e.onForm = 0, 0
}

func (e *waveSheetEngine) target(in *musicVisInput) [wsPoints]float32 {
	var raw [wsPoints]float32
	for j := range wsPoints {
		raw[j] = wsSpectrum(in, wsBandOf(j))
	}
	var h [wsPoints]float32
	rest := 0.09 * (0.55 + 0.45*mvSin(e.breath)) * (1.0 - 0.6*e.act)
	amps := [3]float32{0.16 * e.bass, 0.12 * e.mids, 0.09 * e.treble}
	lift := wsLift*e.push + wsFlareLift*e.flare
	for j := range wsPoints {
		s := (float32(j) + 0.5) / float32(wsPoints)
		wave := rest * mvSin(mvTau*2.0*s+e.waves[3])
		for k := range 3 {
			wave += amps[k] * mvSin(mvTau*e.cycles[k]*s+e.waves[k])
		}
		near := func(k int) float32 { return raw[(j+wsPoints+k-2)%wsPoints] }
		spec := (near(0) + 2.0*near(1) + 3.0*near(2) + 2.0*near(3) + near(4)) / 9.0
		h[j] = wsSoft(wsSpectrumK*spec + wave + lift)
	}
	return h
}

func (e *waveSheetEngine) step(in *musicVisInput) {
	e.light = in.light
	if !e.started {
		e.begin(0x5a3c71b9)
	}
	dt := mvClamp(in.dt, 0, 0.1)
	bass := wsMean(in, 0.0, 0.14)
	mids := wsMean(in, 0.18, 0.5)
	treble := wsMean(in, 0.55, 1.0)
	wsFollow(&e.bass, mvClamp(bass*1.2, 0, 1), dt, 2.0)
	wsFollow(&e.mids, mvClamp(mids*1.5, 0, 1), dt, 1.5)
	wsFollow(&e.treble, mvClamp(treble*1.6, 0, 1), dt, 2.5)
	e.loud += (in.loudness - e.loud) * wsEase(3.0, dt)
	awake := float32(0)
	if in.playing {
		awake = mvClamp(in.loudness*4.0, 0, 1)
	}
	e.act += (awake - e.act) * wsEase(1.5, dt)

	goal := mvClamp(bass*1.3, 0, 1)
	e.carry += dt
	for e.carry >= wsStep {
		e.rate += (wsSpring*(goal-e.push) - wsDamp*e.rate) * wsStep
		e.push += e.rate * wsStep
		e.carry -= wsStep
	}

	e.sinceFlare = min(e.sinceFlare+dt, 10.0)
	if in.beat && e.sinceFlare >= wsFlareGap {
		e.flare, e.glint, e.sinceFlare = 1.0, 1.0, 0.0
	} else {
		e.flare = max(e.flare-dt*wsFlareFall, 0)
		e.glint = max(e.glint-dt*wsGlintFall, 0)
	}
	if e.flare > e.held {
		e.held = e.flare
	}

	pace := [4]float32{0.9 + 1.5*e.loud, 1.7 + 2.0*e.mids, 4.5 + 6.0*e.treble, 0.35}
	for k := range 4 {
		e.waves[k] = wsWrap(e.waves[k], dt*pace[k])
	}
	e.breath = wsWrap(e.breath, dt*0.45)
	turn := 0.18 + 1.1*e.mids
	swingRates := [3]float32{1.0, 0.77, 0.61}
	for k := range 3 {
		e.swing[k] = wsWrap(e.swing[k], dt*turn*swingRates[k])
	}
	e.spin = wsWrap(e.spin, dt*(0.1+0.8*e.mids))

	e.last = e.live
	target := e.target(in)
	var sum float32
	for j := range wsPoints {
		t := target[j]
		rate := float32(10.0)
		if t > e.live.h[j] {
			rate = 40.0
		}
		e.live.h[j] += (t - e.live.h[j]) * wsEase(rate, dt)
		sum += e.live.h[j]
	}
	e.live.flare = e.flare
	e.live.hues = e.tint()
	e.live.seq = e.seq

	meanH := sum / float32(wsPoints)
	baseRate := wsBaseFall
	if meanH > e.base {
		baseRate = wsBaseRise
	}
	e.base += (meanH - e.base) * wsEase(baseRate, dt)

	e.since += dt
	for e.since >= wsPush {
		e.since -= wsPush
		f := float32(1.0)
		if dt > 0 {
			f = mvClamp(1.0-e.since/dt, 0, 1)
		}
		line := e.live
		for j := range wsPoints {
			line.h[j] = mvMix(e.last.h[j], line.h[j], f)
		}
		line.seq = e.seq
		line.flare = e.held
		e.held = e.flare
		e.seq++
		e.head = (e.head + wsLines - 1) % wsLines
		e.ring[e.head] = line
	}
	e.live.seq = e.seq

	if e.morph < 1.0 {
		e.morph = min(e.morph+dt/wsMorphTime, 1.0)
	}
	e.sinceBeat = min(e.sinceBeat+dt, 10.0)
	if in.beat && e.sinceBeat >= wsBeatGap {
		e.beats++
		e.sinceBeat = 0
	}
	e.onForm += dt
	if e.morph >= 1.0 && (e.beats >= wsBeatsPerForm || e.onForm >= wsFormTime) {
		e.at = (e.at + 1) % wsForms
		if e.at == 0 {
			e.seed = mvHash(e.seed ^ 0x9e3779b9)
			e.hues = wsHuesOf(e.seed)
		}
		e.goTo(wsNewForm(e.order[e.at], e.seed))
	}
}

func (e *waveSheetEngine) turn(f wsForm) wsMat {
	v := wsViews[f.kind]
	spin := f.way * e.spin
	yaw := v.yaw*f.way + v.yawSwing*mvSin(e.swing[0])
	if v.spin == wsSpinUp {
		yaw += spin
	}
	pitch := v.pitch + 0.12*f.tilt + v.pitchSwing*mvSin(e.swing[1])
	roll := v.roll * mvSin(e.swing[2])
	axis := float32(0)
	if v.spin == wsSpinAxis {
		axis = spin
	}
	return wsMul(wsRotZ(roll), wsMul(wsRotX(pitch), wsMul(wsRotY(yaw), wsRotZ(axis))))
}

func (e *waveSheetEngine) lens(st wsStage) wsLens {
	t := mvSmooth(0, 1, e.morph)
	v0, v1 := wsViews[e.from.kind], wsViews[e.to.kind]
	return wsLens{
		from:  e.turn(e.from),
		to:    e.turn(e.to),
		t:     t,
		size:  mvMix(v0.size, v1.size, t),
		rise:  mvMix(v0.rise, v1.rise, t),
		shift: mvMix(v0.shift, v1.shift, t),
		cx:    st.cx,
		cy:    st.cy,
		focal: st.unit * wsEye,
	}
}

func (e *waveSheetEngine) project(st wsStage) {
	lens := e.lens(st)
	for n := 0; n <= wsLines; n++ {
		age := e.age(n)
		line := e.line(n)
		for j := range wsPoints {
			h := line.h[j]
			var a, b wsVec3
			if lens.t < 1.0 {
				a = e.from.place(j, age, h, e.base, e.spin)
			}
			if lens.t > 0.0 {
				b = e.to.place(j, age, h, e.base, e.spin)
			} else {
				b = a
			}
			e.points[n][j] = lens.screen(a, b)
		}
	}
}

func (e *waveSheetEngine) closed() bool {
	isRing := func(f wsForm) bool { return f.kind == wsFormTube || f.kind == wsFormCone }
	if e.morph >= 1.0 {
		return isRing(e.to)
	}
	return isRing(e.from) && isRing(e.to)
}

func (e *waveSheetEngine) pen(n int, kind uint8) wsPen {
	age := e.age(n)
	line := e.line(n)
	dither := (float32((line.seq*3)%8) + 0.5) / 8.0
	slot := int(mvClamp(mvFloor(age*3.0+(dither-0.5)*0.7), 0, 2))
	flare := line.flare * mvSqrt(1.0-age)
	if n == 0 {
		flare = max(e.glint, line.flare)
	}
	return wsPen{
		kind:   kind,
		hue:    wsPalette(line.hues)[slot],
		energy: (1.0 - age) * mvMix(0.6, 1.1, e.act),
		flare:  flare,
		act:    e.act,
		odd:    line.seq&1 == 1,
	}
}

func (e *waveSheetEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	canvas.clear(mvInkGround)
	e.step(in)
	if canvas.cols < 2 || canvas.rows < 2 {
		return
	}
	st := wsComputeStage(canvas.cols, canvas.rows)
	e.project(st)

	size := max(int(st.unit/90.0), 1)
	closed := e.closed()
	thick := func(p wsPen) int {
		if p.kind == wsStrokeNewest {
			extra := 0
			if st.unit >= 40.0 {
				extra++
			}
			if p.flare > wsFlareNew {
				extra++
			}
			return size + extra
		}
		return size
	}

	for n := wsLines; n >= 0; n-- {
		kind := wsStrokeHistory
		if n == 0 {
			kind = wsStrokeNewest
		}
		pen := e.pen(n, kind)
		th := thick(pen)
		brush := wsNewBrush()
		for j := 1; j < wsPoints; j++ {
			wsStroke(canvas, e.points[n][j-1], e.points[n][j], pen, th, &brush)
		}
		if closed {
			wsStroke(canvas, e.points[n][wsPoints-1], e.points[n][0], pen, th, &brush)
		}
	}

	for n := wsLines; n >= 0; n-- {
		kind := wsStrokeHistory
		if n == 0 {
			kind = wsStrokeNewest
		}
		pen := e.pen(n, kind)
		glow := pen.glow()
		if glow == mvInkGround {
			continue
		}
		th := thick(pen)
		for j := 1; j < wsPoints; j++ {
			wsHalo(canvas, e.points[n][j-1], e.points[n][j], glow, th)
		}
		if closed {
			wsHalo(canvas, e.points[n][wsPoints-1], e.points[n][0], glow, th)
		}
	}

	for _, j := range wsCrossPoints {
		brush := wsNewBrush()
		for n := range wsLines {
			pen := e.pen(n, wsStrokeAcross)
			wsStroke(canvas, e.points[n][j], e.points[n+1][j], pen, size, &brush)
		}
	}
}

var newWaveSheetDriver = newMusicVisDriver(func() musicVisEngine { return newWaveSheetEngine() })
