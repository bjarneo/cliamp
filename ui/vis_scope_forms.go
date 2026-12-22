package ui

import "math/bits"

// ScopeForms implements the Winamp AVS-style 3D superscope visualizer ported
// from Music: 1024 points morphing across 8 3D shapes (sphere, torus, helix,
// pond, Lissajous knot, star burst, double helix, 4D hypercube) with fading
// trails, beat pulses/shells, and a swirling spectrum fountain beneath.

const (
	sfPoints       = 1024
	sfShapes       = 8
	sfSphere uint8 = 0
	sfTorus  uint8 = 1
	sfHelix  uint8 = 2
	sfSheet  uint8 = 3
	sfKnot   uint8 = 4
	sfStar   uint8 = 5
	sfDNA    uint8 = 6
	sfHyper  uint8 = 7

	sfBeatsPerShape = uint32(8)
	sfShapeTime     = float32(12.0)
	sfBeatless      = float32(2.0)
	sfMorphDur      = float32(1.6)
	sfGap           = float32(1.0 / 3.0)
	sfFlashDur      = float32(0.15)
	sfSpinRest      = float32(0.22)
	sfSpinMids      = float32(2.0)
	sfOrbitRest     = float32(0.05)
	sfOrbitLoud     = float32(0.22)
	sfSpring        = float32(140.0)
	sfDamp          = float32(10.0)
	sfKick          = float32(7.0)
	sfJolt          = float32(0.8)
	sfPaceRest      = float32(0.35)
	sfPaceLoud      = float32(1.3)
	sfScrollRest    = float32(0.03)
	sfScrollLoud    = float32(0.12)
	sfTwistRest     = float32(0.3)
	sfTwistLoud     = float32(1.2)
	sfHyperRest     = float32(0.15)
	sfHyperMids     = float32(0.7)
	sfHyperBass     = float32(0.3)
	sfSizeRest      = float32(0.7)
	sfSizeLoud      = float32(0.1)
	sfSizePush      = float32(0.32)
	sfTimerMax      = float32(60.0)
	sfBandFall      = float32(4.0)
	sfFollowRate    = float32(3.0)
	sfQuietIn       = float32(1.5)
	sfQuietOut      = float32(0.5)

	sfSparks        = 640
	sfJets          = 28
	sfBurst         = 32
	sfBase          = float32(-1.5)
	sfRing          = float32(0.7)
	sfRingDots      = 96
	sfSpout         = float32(0.3)
	sfOutLow        = float32(0.25)
	sfOutHigh       = float32(0.75)
	sfLiftLow       = float32(0.9)
	sfLiftLevel     = float32(0.2)
	sfSwirl         = float32(0.3)
	sfFanRest       = float32(0.5)
	sfFanBass       = float32(1.5)
	sfRateRest      = float32(0.8)
	sfRateLow       = float32(3.0)
	sfRateBass      = float32(9.0)
	sfUpRest        = float32(0.9)
	sfUpLow         = float32(1.3)
	sfUpBass        = float32(1.1)
	sfBurstUp       = float32(2.0)
	sfBurstBass     = float32(0.9)
	sfBurstOut      = float32(0.35)
	sfGravity       = float32(3.0)
	sfHueHeight     = float32(1.1)
	sfFountainTrail = float32(0.35)
	sfShellTrail    = float32(0.6)

	sfPulses     = 4
	sfPulseTime  = float32(0.9)
	sfPulseWidth = float32(0.12)
	sfShells     = 2
	sfShellTime  = float32(1.0)
	sfShellGrow  = float32(0.8)
	sfTrailW     = 192
	sfTrailH     = 128
	sfTrailTime  = float32(0.14)
	sfDist       = float32(4.0)
	sfPitch      = float32(0.24)
	sfViewRows   = float32(3.2)
	sfViewCols   = float32(3.6)
	sfViewMiddle = float32(0.4)
	sfDotUnit    = float32(110.0)
	sfPondTilt   = float32(0.45)
	sfPondRock   = float32(0.3)
	sfPondLean   = float32(0.25)
	sfHalf       = mvTau * 0.5
	sfGolden     = float32(2.399963)
	sfTurns      = float32(16.0)
)

var (
	sfStrands = [sfShapes]struct {
		n      int
		closed bool
	}{
		{sfPoints, false}, {32, true}, {sfPoints, false}, {64, true},
		{sfPoints, true}, {32, false}, {512, false}, {32, false},
	}
	sfAxes    = [3]float32{0.61, 0.43, 0.27}
	sfSpeeds  = [4]float32{0.9, 1.7, 2.9, 4.6}
	sfWeights = [4]float32{0.55, 0.4, 0.3, 0.22}
	sfGains   = [3]float32{1.15, 0.75, 1.9}

	sfShapeHues = [6][2]uint8{
		{mvInkCyan, mvInkMagenta},
		{mvInkOrange, mvInkBlue},
		{mvInkGreen, mvInkMagenta},
		{mvInkYellow, mvInkCyan},
		{mvInkRed, mvInkBlue},
		{mvInkMagenta, mvInkYellow},
	}
	sfFountainHues = [6][4]uint8{
		{mvInkBlue, mvInkCyan, mvInkGreen, mvInkYellow},
		{mvInkMagenta, mvInkRed, mvInkOrange, mvInkYellow},
		{mvInkBlue, mvInkMagenta, mvInkRed, mvInkOrange},
		{mvInkGreen, mvInkCyan, mvInkBlue, mvInkMagenta},
		{mvInkRed, mvInkOrange, mvInkYellow, mvInkGreen},
		{mvInkCyan, mvInkBlue, mvInkMagenta, mvInkRed},
	}
	sfKnots = [6][3]float32{{3, 2, 5}, {2, 3, 7}, {3, 4, 5}, {3, 2, 7}, {2, 5, 3}, {4, 3, 5}}
	sfFreqs = [4][4]float32{{1, 2, 3, 5}, {1, 3, 4, 7}, {2, 3, 5, 8}, {1, 2, 5, 6}}
	sfEdges [32][2]uint8
)

func init() {
	n := 0
	for v := uint8(0); v < 16; v++ {
		for d := range uint8(4) {
			if v&(1<<d) == 0 {
				sfEdges[n] = [2]uint8{v, v | (1 << d)}
				n++
			}
		}
	}
}

type sfVec3 [3]float32
type sfM3 [3][3]float32

func sfVecDot(a, b sfVec3) float32 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func sfLerp(a, b sfVec3, t float32) sfVec3 {
	return sfVec3{mvMix(a[0], b[0], t), mvMix(a[1], b[1], t), mvMix(a[2], b[2], t)}
}

func sfScale(a sfVec3, k float32) sfVec3 { return sfVec3{a[0] * k, a[1] * k, a[2] * k} }

func sfApply(m *sfM3, v sfVec3) sfVec3 {
	return sfVec3{sfVecDot(m[0], v), sfVecDot(m[1], v), sfVecDot(m[2], v)}
}

func sfMul(a, b *sfM3) sfM3 {
	var m sfM3
	for r := range 3 {
		for c := range 3 {
			m[r][c] = a[r][0]*b[0][c] + a[r][1]*b[1][c] + a[r][2]*b[2][c]
		}
	}
	return m
}

func sfTurnX(a float32) sfM3 {
	c, s := mvCos(a), mvSin(a)
	return sfM3{{1, 0, 0}, {0, c, s}, {0, -s, c}}
}

func sfTurnY(a float32) sfM3 {
	c, s := mvCos(a), mvSin(a)
	return sfM3{{c, 0, s}, {0, 1, 0}, {-s, 0, c}}
}

func sfTurnZ(a float32) sfM3 {
	c, s := mvCos(a), mvSin(a)
	return sfM3{{c, -s, 0}, {s, c, 0}, {0, 0, 1}}
}

func sfTumble(turn sfVec3) sfM3 {
	yx := sfTurnY(turn[1])
	tx := sfTurnX(turn[0])
	tz := sfTurnZ(turn[2])
	tmp := sfMul(&yx, &tx)
	return sfMul(&tz, &tmp)
}

func sfAttitude(kind uint8, turn sfVec3, orbit float32) sfM3 {
	if kind != sfSheet {
		return sfTumble(turn)
	}
	tx := sfTurnX(sfPondTilt + sfPondRock*mvSin(turn[0]))
	ty := sfTurnY(turn[1])
	rock := sfMul(&tx, &ty)
	tz := sfTurnZ(sfPondLean * mvSin(turn[2]))
	m1 := sfMul(&tz, &rock)
	to := sfTurnY(-orbit)
	return sfMul(&to, &m1)
}

func sfSubsteps(dt float32) int {
	return max(1, min(13, int(-mvFloor(-dt*120+0.001))))
}

func sfWrap(x, period float32) float32 { return x - period*mvFloor(x/period) }

func sfFade(x float32) float32 {
	y := mvClamp(1-x/64, 0, 1)
	for range 6 {
		y *= y
	}
	return y
}

func sfRank(cell uint8) uint8 {
	switch cell {
	case mvInkGround:
		return 0
	case mvInkDim:
		return 1
	case mvInkMid, mvInkFGDim:
		return 2
	case mvInkLit:
		return 4
	case mvInkHover:
		return 5
	case mvInkCrest:
		return 6
	case mvInkFG:
		return 7
	default:
		if cell >= mvInkRedDim {
			return 2
		}
		return 4
	}
}

func sfHead(class uint8, b float32) uint8 {
	if class == mvInkLit {
		switch {
		case b < 0.2:
			return mvInkDim
		case b < 0.4:
			return mvInkMid
		case b < 0.62:
			return mvInkLit
		case b < 0.86:
			return mvInkHover
		default:
			return mvInkCrest
		}
	}
	if b < 0.3 {
		return mvInkDimOf(class)
	}
	if b < 0.84 {
		return class
	}
	return mvInkFG
}

func sfTail(class uint8, l float32, col, row int, pale bool) uint8 {
	mid, lo := mvInkDimOf(class), mvInkDimOf(class)
	if class == mvInkLit {
		mid, lo = mvInkMid, mvInkDim
	}
	thin := float32(1)
	if pale {
		thin = 0.6
	}
	if l >= 0.45 {
		return mid
	}
	if mvLit(thin*l/0.45, col, row) {
		return lo
	}
	return mvInkGround
}

func sfPut(canvas *musicVisCanvas, col, row, size int, nw uint8) {
	nr := sfRank(nw)
	for r := row; r < row+size; r++ {
		for c := col; c < col+size; c++ {
			if nr > sfRank(canvas.get(c, r)) {
				canvas.set(c, r, nw)
			}
		}
	}
}

type sfParams struct {
	knot  [3]float32
	turns float32
	freq  [4]float32
	star  float32
}

type sfHues struct {
	shape    [2]uint8
	fountain [4]uint8
}

type sfSpark struct {
	at, vel sfVec3
	age     float32
}

type sfDot struct {
	col, row, light float32
	class           uint8
	on, near, spark bool
}

type sfFormPt struct {
	at   sfVec3
	glow float32
	u    float32
}

type sfSound struct {
	bands    [mvBandsCount]float32
	count    int
	groups   [4]float32
	phase    [4]float32
	pulses   [sfPulses][2]float32
	twist    float32
	hyper    float32
	spectrum float32
}

func sfLevelOf(bands *[mvBandsCount]float32, count int, spectrum, x float32) float32 {
	if count == 0 {
		return 0.42 + 0.26*mvSin(mvTau*(1.5*x+spectrum))
	}
	at := mvClamp(x, 0, 1) * float32(count-1)
	i := int(at)
	return mvMix(bands[i], bands[min(i+1, count-1)], at-float32(i))
}

func (s *sfSound) level(x float32) float32 {
	return sfLevelOf(&s.bands, s.count, s.spectrum, x)
}

func (s *sfSound) wave(u float32, p *sfParams) float32 {
	var w float32
	for k := range 4 {
		w += sfWeights[k] * s.groups[k] * mvSin(mvTau*p.freq[k]*u+s.phase[k])
	}
	return w
}

func (s *sfSound) pulse(x float32) float32 {
	var g float32
	for _, p := range s.pulses {
		d := mvAbs(x - p[0])
		if p[1] > 0 && d < sfPulseWidth {
			g += p[1] * (1 - d/sfPulseWidth)
		}
	}
	return min(g, float32(1.2))
}

func sfRestPt(i int) sfVec3 {
	t := (float32(i) + 0.5) / float32(sfPoints)
	polar, a := sfHalf*t, mvTau*mvFract(sfTurns*t)
	r := 0.85 * mvSin(polar)
	return sfVec3{r * mvCos(a), 0.85 * mvCos(polar), r * mvSin(a)}
}

func sfFormOf(kind uint8, i int, s *sfSound, p *sfParams) sfFormPt {
	f := float32(i)
	switch kind {
	case sfTorus:
		j, k := float32(i/32), float32(i%32)
		u := (j + 0.5) / 32.0
		a, b := mvTau*u, mvTau*k/32.0
		band := mvAbs(2*u - 1)
		glow := s.pulse(band)
		tube := 0.16 + 0.3*s.level(band) + 0.07*s.wave(u, p) + 0.12*glow
		r := 0.72 + tube*mvCos(b)
		return sfFormPt{at: sfVec3{r * mvCos(a), tube * mvSin(b), r * mvSin(a)}, glow: glow, u: u}
	case sfHelix:
		t := (f + 0.5) / float32(sfPoints)
		glow := s.pulse(t)
		r := 0.42 + 0.34*s.level(t) + 0.1*s.wave(t, p) + 0.12*glow
		a := mvTau*p.turns*t + s.twist
		return sfFormPt{at: sfVec3{r * mvCos(a), 1.8*t - 0.9, r * mvSin(a)}, glow: glow, u: t}
	case sfSheet:
		j, k := float32(i/64), float32(i%64)
		r := 0.1 + 0.9*j/15.0
		a := mvTau * k / 64.0
		glow := s.pulse(r)
		y := 0.45*s.level(r)*(1-0.4*r) + 0.16*s.wave(1-r, p) + 0.25*glow - 0.2
		return sfFormPt{at: sfVec3{1.1 * r * mvCos(a), y, 1.1 * r * mvSin(a)}, glow: glow, u: r}
	case sfKnot:
		u := f / float32(sfPoints)
		t := mvTau * u
		band := 0.5 - 0.5*mvCos(t)
		glow := s.pulse(band)
		d := 0.62 * (1 + 0.3*s.level(band) + 0.1*s.wave(u, p) + 0.14*glow)
		return sfFormPt{at: sfVec3{d * mvSin(p.knot[0]*t+0.6), d * mvSin(p.knot[1]*t+0.2), d * mvSin(p.knot[2]*t+1.4)}, glow: glow, u: u}
	case sfStar:
		j, k := i/32, float32(i%32)
		y := 1 - 2*(float32(j)+0.5)/32.0
		r := mvSqrt(max(float32(0), 1-y*y))
		a := float32(j)*sfGolden + p.star
		band := float32((j*13)%32) / 31.0
		t := (k + 1) / 32.0
		glow := s.pulse(t)
		d := 0.06 + t*(0.45+0.8*s.level(band)+0.08*s.wave(t, p)+0.22*glow)
		return sfFormPt{at: sfVec3{r * mvCos(a) * d, y * d, r * mvSin(a) * d}, glow: glow, u: float32(j)/32.0 + 0.3*t}
	case sfDNA:
		strand, k := float32(i/512), float32(i%512)
		t := (k + 0.5) / 512.0
		glow := s.pulse(t)
		r := 0.4 + 0.28*s.level(t) + 0.08*s.wave(t, p) + 0.1*glow
		a := sfHalf*p.turns*t + sfHalf*strand + s.twist
		return sfFormPt{at: sfVec3{r * mvCos(a), 1.9*t - 0.95, r * mvSin(a)}, glow: glow, u: 0.5*t + 0.5*strand}
	case sfHyper:
		e, k := i/32, float32(i%32)
		va, vb := sfEdges[e][0], sfEdges[e][1]
		t := k / 31.0
		corner := func(v uint8, d uint) float32 {
			if v&(1<<d) != 0 {
				return 1
			}
			return -1
		}
		var q [4]float32
		for d := range uint(4) {
			q[d] = mvMix(corner(va, d), corner(vb, d), t)
		}
		c1, s1 := mvCos(s.hyper), mvSin(s.hyper)
		x, w := q[0]*c1-q[3]*s1, q[0]*s1+q[3]*c1
		c2, s2 := mvCos(0.7*s.hyper+0.5), mvSin(0.7*s.hyper+0.5)
		z, w := q[2]*c2-w*s2, q[2]*s2+w*c2
		k4 := 1.05 / (2.6 - 0.8*w)
		at := sfVec3{x * k4, q[1] * k4, z * k4}
		band := float32((e*11)%32) / 31.0
		glow := s.pulse(band)
		bow := (0.18*s.level(band) + 0.06*s.wave(t, p) + 0.1*glow) * mvSin(sfHalf*t)
		ln := max(float32(0.1), mvSqrt(sfVecDot(at, at)))
		dim := float32(bits.TrailingZeros8(va ^ vb))
		return sfFormPt{at: sfScale(at, 1+bow/ln), glow: glow, u: (dim + 0.5*t) / 4.0}
	default:
		t := (f + 0.5) / float32(sfPoints)
		polar := sfHalf * t
		y, r := mvCos(polar), mvSin(polar)
		u := mvFract(sfTurns * t)
		band := mvAbs(y)
		glow := s.pulse(band)
		d := 0.84 + 0.26*s.level(band) + 0.09*s.wave(u, p) + 0.12*glow
		a := mvTau * u
		return sfFormPt{at: sfVec3{r * mvCos(a) * d, y * d, r * mvSin(a) * d}, glow: glow, u: 0.5 + 0.5*y}
	}
}

type sfTrail struct {
	light      [sfTrailW * sfTrailH]uint16
	class      [sfTrailW * sfTrailH]uint8
	w, h       int
	scale      float32
	cols, rows int
}

func (tr *sfTrail) fit(cols, rows int) {
	if tr.cols == cols && tr.rows == rows {
		return
	}
	s := max(float32(1), max(float32(cols)/float32(sfTrailW), float32(rows)/float32(sfTrailH)))
	tr.scale = s
	tr.w = max(1, min(sfTrailW, int(float32(cols)/s)+1))
	tr.h = max(1, min(sfTrailH, int(float32(rows)/s)+1))
	tr.cols, tr.rows = cols, rows
	clear(tr.light[:])
}

func (tr *sfTrail) decay(keep float32) {
	k := uint32(mvClamp(keep, 0, 1) * 65536)
	n := tr.w * tr.h
	for i := range n {
		tr.light[i] = uint16((uint32(tr.light[i]) * k) >> 16)
	}
}

func (tr *sfTrail) stamp(col, row int, light float32, class uint8) {
	if col < 0 || row < 0 {
		return
	}
	x, y := int(float32(col)/tr.scale), int(float32(row)/tr.scale)
	if x >= tr.w || y >= tr.h {
		return
	}
	i := y*tr.w + x
	v := uint16(mvClamp(light, 0, 1) * 65535)
	if v >= tr.light[i] {
		tr.light[i], tr.class[i] = v, class
	}
}

func (tr *sfTrail) draw(canvas *musicVisCanvas, pale bool) {
	cols, rows := canvas.cols, canvas.rows
	w, h, s := tr.w, tr.h, tr.scale
	cells := canvas.cells
	if s < 1.5 {
		for row := range rows {
			y := min(h-1, int(float32(row)/s)) * w
			line := cells[row*cols : (row+1)*cols]
			for col := range cols {
				i := y + min(w-1, int(float32(col)/s))
				l := tr.light[i]
				if l == 0 {
					line[col] = mvInkGround
				} else {
					line[col] = sfTail(tr.class[i], float32(l)/65535.0, col, row, pale)
				}
			}
		}
		return
	}
	for row := range rows {
		by := (float32(row)+0.5)/s - 0.5
		y0 := mvFloor(by)
		fy := by - y0
		ya := max(0, min(h-1, int(y0))) * w
		yb := max(0, min(h-1, int(y0)+1)) * w
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			bx := (float32(col)+0.5)/s - 0.5
			x0 := mvFloor(bx)
			fx := bx - x0
			xa := max(0, min(w-1, int(x0)))
			xb := max(0, min(w-1, int(x0)+1))
			c0, c1, c2, c3 := ya+xa, ya+xb, yb+xa, yb+xb
			a, b, c, d := tr.light[c0], tr.light[c1], tr.light[c2], tr.light[c3]
			if a|b|c|d == 0 {
				line[col] = mvInkGround
				continue
			}
			l := mvMix(mvMix(float32(a), float32(b), fx), mvMix(float32(c), float32(d), fx), fy) / 65535.0
			best := c0
			if b > tr.light[best] {
				best = c1
			}
			if c > tr.light[best] {
				best = c2
			}
			if d > tr.light[best] {
				best = c3
			}
			line[col] = sfTail(tr.class[best], l, col, row, pale)
		}
	}
}

type sfView struct {
	cx, cy, focal, unit float32
	cam                 sfM3
	dot                 int
}

func (v *sfView) eye(m *sfM3, p sfVec3) sfVec3 {
	e := sfApply(m, p)
	return sfVec3{e[0], e[1], e[2] + sfDist}
}

func (v *sfView) cell(e sfVec3) (float32, float32, bool) {
	if e[2] < 0.5 {
		return 0, 0, false
	}
	return v.cx + v.focal*e[0]/e[2], v.cy - v.focal*e[1]/e[2], true
}

func sfDepth(e sfVec3) float32 { return mvClamp((sfDist+1.25-e[2])/2.5, 0, 1) }

type scopeFormsEngine struct {
	seed         uint32
	order        [sfShapes]uint8
	item         sfParams
	from, to     uint8
	params       [2]sfParams
	slot         int
	morph, bloom float32
	beats        uint32
	sinceChange  float32
	sinceBeat    float32
	hues         sfHues
	way          [3]float32
	swirl, fan   float32
	turn, spin   sfVec3
	orbit        float32
	hyper, twist float32
	phase        [4]float32
	scroll       float32
	push, rate   float32
	pulses       [sfPulses]float32
	nextPulse    int
	shells       [sfShells]float32
	nextShell    int
	flash        float32
	sinceFlash   float32
	flashes      uint32
	bands        [mvBandsCount]float32
	count        int
	groups       [4]float32
	bass, mids   float32
	treble, loud float32
	quiet, clock float32
	sparks       [sfSparks]sfSpark
	cursor       int
	credit       float32
	trail        sfTrail
	dots         [sfPoints]sfDot
	forms        [sfPoints]sfFormPt
}

func newScopeFormsEngine() musicVisEngine {
	const seed uint32 = 0x53434f50
	e := &scopeFormsEngine{
		seed: seed, morph: 1, sinceFlash: 1, quiet: 1,
		pulses: [sfPulses]float32{-1, -1, -1, -1},
		shells: [sfShells]float32{-1, -1},
	}
	for i := range sfSparks {
		e.sparks[i].age = -1
	}
	ord := [sfShapes]uint8{sfSphere, sfTorus, sfHelix, sfSheet, sfKnot, sfStar, sfDNA, sfHyper}
	for k := sfShapes - 1; k >= 1; k-- {
		j := int(mvHash2(seed, uint32(k)) % uint32(k+1))
		ord[k], ord[j] = ord[j], ord[k]
	}
	if ord[0] == sfSphere {
		j := 1 + int(seed%7)
		ord[0], ord[j] = ord[j], ord[0]
	}
	e.order = ord
	e.item = sfParams{
		knot:  sfKnots[int(seed>>4)%len(sfKnots)],
		turns: 4 + float32((seed>>7)&3),
		freq:  sfFreqs[int(seed>>10)%len(sfFreqs)],
		star:  mvTau * mvUnit(seed^0x77),
	}
	e.hues = sfHues{
		shape:    sfShapeHues[int(seed>>13)%len(sfShapeHues)],
		fountain: sfFountainHues[int(seed>>17)%len(sfFountainHues)],
	}
	for k := range 3 {
		if seed&(1<<(20+k)) == 0 {
			e.way[k] = 1
		} else {
			e.way[k] = -1
		}
	}
	if seed&(1<<24) == 0 {
		e.swirl = 1
	} else {
		e.swirl = -1
	}
	e.from, e.to = e.order[0], e.order[0]
	e.params = [2]sfParams{e.item, e.item}
	e.turn = sfVec3{mvTau * mvUnit(seed^0x31), mvTau * mvUnit(seed^0x32), mvTau * mvUnit(seed^0x33)}
	return e
}

func (e *scopeFormsEngine) resize(cols, rows int) {
	e.trail.fit(cols, rows)
}

func (e *scopeFormsEngine) size() float32 {
	return sfSizeRest + sfSizeLoud*e.loud + sfSizePush*e.push
}

func (e *scopeFormsEngine) jet(x, up, out float32) sfSpark {
	lvl := sfLevelOf(&e.bands, e.count, mvUnit(e.seed^0x41), mvAbs(2*x-1))
	a := e.fan + mvTau*x
	c, s := mvCos(a), mvSin(a)
	away, round := mvMix(sfOutLow, sfOutHigh, lvl)+out, sfSwirl*e.swirl
	return sfSpark{
		at:  sfVec3{sfSpout * c, sfBase, sfSpout * s},
		vel: sfVec3{c*away - s*round, up * (sfLiftLow + sfLiftLevel*lvl), s*away + c*round},
		age: 0,
	}
}

func (e *scopeFormsEngine) spawn(count int, up, out float32) {
	slot := e.cursor
	for k := range count {
		for range sfSparks {
			if e.sparks[slot].age < 0 {
				break
			}
			slot = (slot + 1) % sfSparks
		}
		e.sparks[slot] = e.jet(float32(k)/float32(count), up, out)
		slot = (slot + 1) % sfSparks
	}
	e.cursor = slot
}

func (e *scopeFormsEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	e.trail.fit(cols, rows)
	dt := mvClamp(in.dt, 0, 0.1)

	// Step audio & state
	n := min(in.bands, mvBandsCount)
	if n != e.count {
		clear(e.bands[:])
		e.count = n
	}
	fall := mvClamp(dt*sfBandFall, 0, 1)
	for i := range n {
		l := in.levels[i]
		if l > e.bands[i] {
			e.bands[i] = l
		} else {
			e.bands[i] += (l - e.bands[i]) * fall
		}
	}
	meanRange := func(from, to float32) float32 {
		if n == 0 {
			return 0
		}
		a := int(from * float32(n))
		b := min(n, max(a+1, int(to*float32(n))))
		if a >= b {
			return 0
		}
		var sum float32
		for i := a; i < b; i++ {
			sum += e.bands[i]
		}
		return sum / float32(b-a)
	}
	raw := [4]float32{meanRange(0, 0.14), meanRange(0.14, 0.35), meanRange(0.35, 0.6), meanRange(0.6, 1)}
	for i := range 4 {
		e.groups[i] = mvClamp(raw[i], 0, 1)
	}
	e.bass = mvClamp(raw[0]*sfGains[0], 0, 1)
	e.mids = mvClamp((raw[1]+raw[2])*sfGains[1], 0, 1)
	e.treble = mvClamp(raw[3]*sfGains[2], 0, 1)
	flw := mvClamp(dt*sfFollowRate, 0, 1)
	e.loud += (in.loudness - e.loud) * flw
	if !in.playing || in.loudness < 0.02 {
		e.quiet = min(float32(1), e.quiet+dt/sfQuietIn)
	} else {
		e.quiet = max(float32(0), e.quiet-dt/sfQuietOut)
	}

	e.clock = sfWrap(e.clock+dt, 4096)
	pace := sfPaceRest + sfPaceLoud*e.loud
	for i := range 4 {
		e.phase[i] = sfWrap(e.phase[i]+dt*sfSpeeds[i]*pace, mvTau)
	}
	e.scroll = mvFract(e.scroll + dt*(sfScrollRest+sfScrollLoud*e.loud))
	e.twist = sfWrap(e.twist+dt*(sfTwistRest+sfTwistLoud*e.loud), mvTau)
	// The second rotation of the hypercube uses 0.7 of this angle. It ends 10
	// turns with a full turn, so the shape does not jump at the wrap.
	e.hyper = sfWrap(e.hyper+dt*(sfHyperRest+sfHyperMids*e.mids+sfHyperBass*e.bass), 10*mvTau)
	e.orbit = sfWrap(e.orbit+dt*(sfOrbitRest+sfOrbitLoud*e.loud), mvTau)
	e.fan = sfWrap(e.fan+dt*(sfFanRest+sfFanBass*e.bass)*e.swirl, mvTau)
	spin := sfSpinRest + sfSpinMids*e.mids
	for k := range 3 {
		want := spin * sfAxes[k] * e.way[k]
		e.spin[k] += (want - e.spin[k]) * flw
		e.turn[k] = sfWrap(e.turn[k]+dt*e.spin[k], mvTau)
	}
	if in.beat {
		e.rate += sfKick
		for k := range 3 {
			e.spin[k] += sfJolt * sfSpinMids * sfAxes[k] * e.way[k]
		}
	}
	target := e.bass * (1 - e.quiet)
	steps := sfSubsteps(dt)
	part := dt / float32(steps)
	for range steps {
		e.rate += (sfSpring*(target-e.push) - sfDamp*e.rate) * part
		e.push += e.rate * part
	}
	e.sinceFlash = min(e.sinceFlash+dt, sfTimerMax)
	e.sinceBeat = min(e.sinceBeat+dt, sfTimerMax)
	e.flash = max(float32(0), e.flash-dt/sfFlashDur)
	for i := range sfPulses {
		if e.pulses[i] >= 0 {
			e.pulses[i] += dt
			if e.pulses[i] > sfPulseTime*1.4 {
				e.pulses[i] = -1
			}
		}
	}
	for i := range sfShells {
		if e.shells[i] >= 0 {
			e.shells[i] += dt
			if e.shells[i] > sfShellTime {
				e.shells[i] = -1
			}
		}
	}
	if in.beat {
		e.sinceBeat = 0
		if e.morph >= 1 {
			e.beats++
		}
		e.pulses[e.nextPulse] = 0
		e.nextPulse = (e.nextPulse + 1) % sfPulses
		e.shells[e.nextShell] = 0
		e.nextShell = (e.nextShell + 1) % sfShells
		if e.sinceFlash >= sfGap-0.001 {
			e.flash, e.sinceFlash = 1, 0
			e.flashes++
		}
		e.spawn(sfBurst, sfBurstUp+sfBurstBass*e.bass, sfBurstOut)
	}
	if in.playing && e.quiet < 0.5 {
		e.sinceChange = min(e.sinceChange+dt, sfTimerMax)
	}
	if e.morph < 1 {
		e.morph = min(float32(1), e.morph+dt/sfMorphDur)
		if e.morph >= 1 {
			e.from = e.to
			e.params[0] = e.params[1]
		}
	} else if e.beats >= sfBeatsPerShape || (e.sinceChange >= sfShapeTime && e.sinceBeat >= sfBeatless) {
		e.slot = (e.slot + 1) % sfShapes
		e.from = e.to
		e.params[0] = e.params[1]
		e.to = e.order[e.slot]
		e.params[1] = e.item
		e.morph, e.bloom, e.beats, e.sinceChange = 0, 0.25, 0, 0
	}

	// Step fountain
	calm := 1 - e.quiet
	fRate := sfRateRest*e.quiet + (sfRateLow+sfRateBass*e.bass)*calm
	fUp := sfUpRest*e.quiet + (sfUpLow+sfUpBass*e.bass)*calm
	for range steps {
		e.credit += fRate * part
		for e.credit >= 1 {
			e.credit--
			e.spawn(sfJets, fUp, 0)
		}
		for i := range sfSparks {
			sp := &e.sparks[i]
			if sp.age < 0 {
				continue
			}
			sp.vel[1] -= sfGravity * part
			sp.at[0] += sp.vel[0] * part
			sp.at[1] += sp.vel[1] * part
			sp.at[2] += sp.vel[2] * part
			sp.age += part
			if (sp.at[1] < sfBase && sp.vel[1] < 0) || sp.age > 4 {
				sp.age = -1
			}
		}
	}

	// Render
	w, h := float32(cols), float32(rows)
	unit := max(float32(0.3), min(h/sfViewRows, w/sfViewCols))
	tx, ty := sfTurnX(sfPitch), sfTurnY(e.orbit)
	view := sfView{
		cx: w * 0.5, cy: h * sfViewMiddle,
		focal: unit * sfDist, unit: unit,
		cam: sfMul(&tx, &ty),
		dot: 1 + int(unit/sfDotUnit),
	}

	e.trail.decay(sfFade(dt / sfTrailTime))
	e.trail.draw(canvas, in.light)

	// Draw fountain ring and dots
	specPhase := mvUnit(e.seed ^ 0x41)
	for k := range sfRingDots {
		a := mvTau * float32(k) / float32(sfRingDots)
		band := mvAbs(2*float32(k)/float32(sfRingDots) - 1)
		ev := view.eye(&view.cam, sfVec3{sfRing * mvCos(a), sfBase, sfRing * mvSin(a)})
		col, row, ok := view.cell(ev)
		if !ok {
			continue
		}
		lvl := sfLevelOf(&e.bands, e.count, specPhase, band)
		b := 0.1 + 0.2*sfDepth(ev) + 0.45*lvl*calm + 0.2*e.flash
		sfPut(canvas, int(mvFloor(col)), int(mvFloor(row)), view.dot, sfHead(mvInkLit, b))
	}
	fEnergy := 0.2 + 0.8*calm
	for i := range sfSparks {
		sp := &e.sparks[i]
		if sp.age < 0 {
			continue
		}
		ev := view.eye(&view.cam, sp.at)
		col, row, ok := view.cell(ev)
		if !ok {
			continue
		}
		ic, ir := int(mvFloor(col)), int(mvFloor(row))
		high := mvClamp((sp.at[1]-sfBase)/sfHueHeight, 0, 0.999)
		hue := e.hues.fountain[int(high*4)]
		falling := mvClamp(-sp.vel[1]/1.5, 0, 1)
		b := (0.2 + 0.55*high + 0.3*sfDepth(ev) - 0.25*falling) * fEnergy
		sfPut(canvas, ic, ir, view.dot, sfHead(hue, b))
		e.trail.stamp(ic, ir, sfFountainTrail*b, hue)
	}

	// Project shape
	var pulses [sfPulses][2]float32
	for i, age := range e.pulses {
		if age >= 0 {
			pulses[i] = [2]float32{age / sfPulseTime, 1 - age/(sfPulseTime*1.4)}
		}
	}
	snd := sfSound{
		bands: e.bands, count: e.count, groups: e.groups, phase: e.phase,
		pulses: pulses, twist: e.twist, hyper: e.hyper, spectrum: specPhase,
	}
	mFrom := sfAttitude(e.from, e.turn, e.orbit)
	mTo := sfAttitude(e.to, e.turn, e.orbit)
	mRest := sfTumble(e.turn)
	sz := e.size()
	energy := (0.5 + 0.5*e.loud) * (1 - 0.6*e.quiet)
	rested := mvSmooth(0, 1, e.quiet)
	jitter := 0.025 * e.treble * (1 - rested)
	tick := uint32(mvFloor(e.clock * 30))
	blink := uint32(mvFloor(e.clock * 10))

	for i := range sfPoints {
		to := sfFormOf(e.to, i, &snd, &e.params[1])
		e.forms[i] = to
		toAt := sfApply(&mTo, to.at)
		at, glow, u := toAt, to.glow, to.u
		if e.morph < 1 {
			from := sfFormOf(e.from, i, &snd, &e.params[0])
			t := mvSmooth(0, 1, e.morph*1.6-0.6*float32(i)/float32(sfPoints))
			at = sfLerp(sfApply(&mFrom, from.at), toAt, t)
			ln := max(float32(0.25), mvSqrt(sfVecDot(at, at)))
			at = sfScale(at, 1+e.bloom*mvSin(sfHalf*t)/ln)
			glow = mvMix(from.glow, to.glow, t)
			if t < 0.5 {
				u = from.u
			}
		}
		if rested > 0 {
			at = sfLerp(at, sfApply(&mRest, sfRestPt(i)), rested)
		}
		at = sfScale(at, sz)
		if jitter > 0 {
			hsh := mvHash2(uint32(i), tick)
			at[0] += jitter * (float32(hsh&1023)/1023.0 - 0.5)
			at[1] += jitter * (float32((hsh>>10)&1023)/1023.0 - 0.5)
			at[2] += jitter * (float32((hsh>>20)&1023)/1023.0 - 0.5)
		}
		ev := view.eye(&view.cam, at)
		col, row, ok := view.cell(ev)
		if !ok {
			e.dots[i] = sfDot{}
			continue
		}
		d := sfDepth(ev)
		light := (0.12+0.88*d)*energy + (0.7*glow+0.4*e.flash)*(1-rested)
		var class uint8
		switch int(mvFract(u+e.scroll) * 3) {
		case 0:
			class = e.hues.shape[0]
		case 1:
			class = mvInkLit
		default:
			class = e.hues.shape[1]
		}
		spark := rested < 0.5 && mvUnit(mvHash2(uint32(i)^0x5bd1, blink+uint32(i%7))) > 0.995-0.08*e.treble
		e.dots[i] = sfDot{col: col, row: row, light: light, class: class, on: true, near: d > 0.72, spark: spark}
	}

	// Draw shells
	mShell := sfMul(&view.cam, &mTo)
	sCalm := 1 - rested
	for _, age := range e.shells {
		if age < 0 {
			continue
		}
		left := 1 - mvClamp(age/sfShellTime, 0, 1)
		light := left * left * sCalm
		k := sz * (1 + sfShellGrow*(1-left*left*left))
		for i := range sfPoints {
			p := sfApply(&mShell, e.forms[i].at)
			ev := sfVec3{p[0] * k, p[1] * k, p[2]*k + sfDist}
			col, row, ok := view.cell(ev)
			if !ok {
				continue
			}
			ic, ir := int(mvFloor(col)), int(mvFloor(row))
			if mvLit(2.5*light, ic, ir) {
				b := (0.15 + 0.5*sfDepth(ev)) * light
				sfPut(canvas, ic, ir, 1, sfHead(e.dots[i].class, b))
				e.trail.stamp(ic, ir, sfShellTrail*b*(1-left), e.dots[i].class)
			}
		}
	}

	// Draw shape segments & points
	kind := e.to
	if e.morph < 0.5 {
		kind = e.from
	}
	st := sfStrands[kind]
	reach := max(float32(3), view.unit*0.45)
	seg := func(i, j int, rch float32) {
		a, b := e.dots[i], e.dots[j]
		if !a.on || !b.on {
			return
		}
		dx, dy := b.col-a.col, b.row-a.row
		dist := max(mvAbs(dx), mvAbs(dy))
		if dist < 1.5 || dist > rch {
			return
		}
		nw := sfHead(a.class, 0.8*min(a.light, b.light))
		steps := int(dist)
		for k := 1; k <= steps; k++ {
			t := float32(k) / dist
			sfPut(canvas, int(mvFloor(a.col+dx*t)), int(mvFloor(a.row+dy*t)), 1, nw)
		}
	}
	if st.n > 1 && e.quiet < 0.6 {
		for i := range sfPoints {
			var j int
			if (i+1)%st.n != 0 {
				j = i + 1
			} else if st.closed {
				j = i + 1 - st.n
			} else {
				continue
			}
			seg(i, j, reach)
		}
		if kind == sfDNA {
			for k := 16; k < 512; k += 32 {
				seg(k, k+512, reach*2)
			}
		}
	}
	for i := range sfPoints {
		d := e.dots[i]
		if !d.on {
			continue
		}
		col, row := int(mvFloor(d.col)), int(mvFloor(d.row))
		size := view.dot
		if view.unit > 60 && d.near {
			size++
		}
		if d.spark {
			sfPut(canvas, col, row, size, mvInkFG)
			for _, off := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				sfPut(canvas, col+off[0]*size, row+off[1]*size, size, mvInkFGDim)
			}
		} else {
			sfPut(canvas, col, row, size, sfHead(d.class, d.light))
		}
		e.trail.stamp(col, row, 0.15+0.55*min(d.light, float32(1)), d.class)
	}
}

func newScopeFormsDriver() visModeDriver {
	return newMusicVisDriver(newScopeFormsEngine)()
}
