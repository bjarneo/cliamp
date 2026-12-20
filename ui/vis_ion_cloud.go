package ui

// Ion Cloud: 3D long-exposure particle visualizer with 3 to 5 drifting charged
// orbs, thousands of orbiting ions curving under magnetic gyro forces, bridge
// arcs between orbs, bass kick sparks, beat flares, and treble sparkles,
// inspired by Magnetosphere.

const (
	icIons       = 3000
	icOrbs       = 5
	icJetsLeast  = 7
	icJets       = 10
	icBufSize    = 240 * 150
	icLightMax   = uint16(0x0fff)
	icHueShift   = 12
	icTableSize  = 1024
	icBoxCols    = float32(5.0)
	icBoxRows    = float32(3.6)
	icStep       = float32(1.0 / 120.0)
	icLongest    = float32(0.1)
	icMostSteps  = 12
	icRunSteps   = 48
	icFade       = float32(0.5)
	icSpeed      = float32(1.6)
	icSpeedSprd  = float32(0.03)
	icSpeedMids  = float32(0.22)
	icCruise     = float32(0.3)
	icPull       = float32(7.0)
	icSoft2      = float32(0.1 * 0.1)
	icLeaveLeast = float32(0.35)
	icLeaveMost  = float32(1.2)
	icLeaveSprd  = float32(0.04)
	icCrossTime  = float32(0.35)
	icSteer      = float32(1.0)
	icBridgeLit  = float32(0.8)
	icBridgeFr2  = float32(0.3 * 0.3)
	icBridgeTo2  = float32(0.6 * 0.6)
	icStart      = float32(0.72)
	icStartSprd  = float32(0.04)
	icOut        = float32(0.15)
	icGyroRest   = float32(2.0)
	icGyroMids   = float32(4.0)
	icCurl2      = float32(0.35 * 0.35)
	icTiltLeast  = float32(0.2)
	icTiltMost   = float32(1.2)
	icFanRest    = float32(0.04)
	icFanMids    = float32(0.12)
	icSpinRest   = float32(0.5)
	icSpinLoud   = float32(1.0)
	icNozzle     = float32(1.3)
	icNozzleSprd = float32(0.12)
	icDrift      = float32(0.15)
	icDriftWave  = float32(5.0)
	icDriftRate  = float32(1.0)
	icCapture2   = float32(0.05 * 0.05)
	icEdge       = float32(1.65)
	icFar        = float32(2.05)
	icTopFade    = float32(10.0)
	icLife       = float32(2.2)
	icLifeSprd   = float32(0.6)
	icEnd        = float32(0.35)

	icPacket      = float32(0.7)
	icPacketWidth = float32(0.5)
	icPacketBase  = float32(0.4)
	icPacketMean  = icPacketBase + (1.0-icPacketBase)*icPacketWidth*0.5

	icKick       = float32(14.0)
	icKickMost   = float32(12.0)
	icPushTime   = float32(0.03)
	icKickShare  = float32(1.0)
	icShareMost  = float32(0.3)
	icKickOut    = float32(0.7)
	icKickReach2 = float32(0.5)
	icSparkLife  = float32(0.3)
	icBurstFall  = float32(0.3)
	icStreak     = float32(0.3)
	icStreakFrom = float32(1.5)
	icJitter     = float32(1.8)
	icHeldFall   = float32(1.3)

	icActiveRest  = float32(0.45)
	icActiveLoud  = float32(0.4)
	icPaceRest    = float32(0.5)
	icPaceLoud    = float32(0.7)
	icGainRest    = float32(0.8)
	icGainLoud    = float32(0.1)
	icShine       = float32(1800.0)
	icSpeedRef    = float32(1.6)
	icDepthLight  = float32(0.45)
	icNearLeast   = float32(0.45)
	icNearMost    = float32(1.6)
	icRefSize     = float32(150.0 * 0.26)
	icScaleRef    = icRefSize
	icKnee        = float32(375.0)
	icTopX        = float32(3.5)
	icLeastX      = float32(0.75)
	icDitherSlope = float32(2.5)

	icCoreRest       = float32(0.04)
	icCoreLoud       = float32(0.015)
	icCoreFlare      = float32(0.03)
	icCoreLeast      = float32(0.7)
	icStarFrom       = float32(0.05)
	icStarTo         = float32(0.15)
	icRing           = float32(1.0)
	icRingLeast      = float32(1.2)
	icHaloRadius     = float32(0.06)
	icHaloReach      = float32(3.0)
	icHaloBlast      = float32(0.5)
	icHaloFlare      = float32(0.8)
	icHaloRest       = float32(160.0)
	icHaloLoud       = float32(175.0)
	icHaloFlareLight = float32(1100.0)
	icLightHalo      = float32(0.7)
	icBurstShare     = float32(0.6)
	icFlareTime      = float32(0.4)
	icFlareLight     = float32(4.5)
	icFlareReach2    = float32(0.15)
	icFlareHome2     = float32(0.5)
	icFlareGap       = float32(1.0 / 3.0)
	icSpark          = float32(2.4)
	icGlintRate      = float32(30.0)
	icGlintCols      = 100

	icDist       = float32(4.0)
	icNear       = float32(0.6)
	icYawRest    = float32(0.04)
	icYawLoud    = float32(0.12)
	icPitch      = float32(0.5)
	icPitchSwing = float32(0.15)
	icTiltRate   = float32(0.07)
	icDriftRest  = float32(0.05)
	icDriftLoud  = float32(0.12)
	icPrecess    = float32(0.06)
	icReach      = float32(1.12)
	icAxisTip    = float32(0.55)

	icWarmSteps = 6
	icWarmStep  = float32(0.2)

	icBassShare   = 14
	icBassGain    = float32(1.2)
	icMidsGain    = float32(1.5)
	icTrebleGain  = float32(1.6)
	icLoudRate    = float32(3.0)
	icMidsRise    = float32(12.0)
	icMidsFall    = float32(2.0)
	icTrebleRate  = float32(10.0)
	icBlend       = float32(2.0)
	icNarrowShare = float32(0.32)
	icLeastShare  = float32(0.1)
	icLanes       = 60

	icGoesHome uint8 = 0
	icGoesNext uint8 = 1
	icGoesBack uint8 = 2
)

var icHueSlots = [icOrbs]int{0, 1, 2, 1, 2}

var icSlots [3][icLanes]uint8

func init() {
	for c := range 3 {
		for lane := range icLanes {
			var best uint8
			var most uint32
			for k := range c + 3 {
				h := mvHash2(uint32(lane)^0x1a2b, uint32(k))
				if k == 0 || h > most {
					best, most = uint8(k), h
				}
			}
			icSlots[c][lane] = best
		}
	}
}

type icV3 [3]float32

func icAdd(a, b icV3, t float32) icV3 {
	return icV3{a[0] + b[0]*t, a[1] + b[1]*t, a[2] + b[2]*t}
}

func icSub(a, b icV3) icV3 {
	return icV3{a[0] - b[0], a[1] - b[1], a[2] - b[2]}
}

func icScale(a icV3, t float32) icV3 {
	return icV3{a[0] * t, a[1] * t, a[2] * t}
}

func icDot(a, b icV3) float32 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func icCross(a, b icV3) icV3 {
	return icV3{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func icUnitVec(a icV3) icV3 {
	length := mvSqrt(icDot(a, a))
	if length > 1e-6 {
		return icScale(a, 1.0/length)
	}
	return icV3{0, 1, 0}
}

func icLerp(a, b icV3, t float32) icV3 {
	return icAdd(icScale(a, 1.0-t), b, t)
}

func icRotate(v, a icV3, c, s float32) icV3 {
	return icAdd(icAdd(icScale(v, c), icCross(a, v), s), a, icDot(a, v)*(1.0-c))
}

func icTurn(phase, by float32) float32 {
	next := phase + by
	return next - mvTau*mvFloor(next/mvTau)
}

func icDecay(x float32) float32 {
	y := mvClamp(x, 0, 6.0) / 16.0
	e := float32(1.0) / (1.0 + y*(1.0+y*(0.5+y*(1.0/6.0+y/24.0))))
	for range 4 {
		e *= e
	}
	return e
}

func icBell(a, b, c uint32) float32 {
	return float32((a&0xff)+(b&0xff)+(c&0xff))/382.5 - 1.0
}

func icStage(cols, rows int) (free, middle, across, size float32) {
	cw, rh := float32(cols), float32(rows)
	s := min(cw*icNarrowShare/1.45, rh*icNarrowShare)
	if s < 0.5 {
		s = 0.5
	}
	return rh, 0.5, 0.5, s
}

func icIonsFor(cols, rows int) int {
	_, _, _, sz := icStage(cols, rows)
	size := sz / icRefSize
	n := int(float32(icIons) * mvClamp(size*size, icLeastShare, 1.0))
	if n < 40 {
		return 40
	}
	if n > icIons {
		return icIons
	}
	return n
}

type icOrb struct {
	base   icV3
	amp    icV3
	pace   icV3
	phase  icV3
	axis   icV3
	charge float32
	hue    uint8
	jets   int
	tilt   [icJets]float32
	side   [icJets]float32
	phase0 [icJets]float32
	goes   [icJets]uint8
	leave  [icJets]float32
}

func (o *icOrb) at(drift float32) icV3 {
	return icV3{
		o.base[0] + o.amp[0]*mvSin(o.pace[0]*drift+o.phase[0]),
		o.base[1] + o.amp[1]*mvSin(o.pace[1]*drift+o.phase[1]),
		o.base[2] + o.amp[2]*mvSin(o.pace[2]*drift+o.phase[2]),
	}
}

type icPlan struct {
	seed  uint32
	count int
	orbs  [icOrbs]icOrb
}

func icMakePlan(seed uint32) icPlan {
	count := 3 + int(seed%3)
	start := mvTau * mvUnit(seed^0x31)
	first := int((seed >> 4) % 7)
	way := 1
	if (seed>>8)&1 != 0 {
		way = -1
	}
	p := icPlan{seed: seed, count: count}
	for k := range icOrbs {
		orb := &p.orbs[k]
		h := mvHash2(seed, uint32(k+1))
		r := func(salt uint32) float32 { return mvUnit(h ^ salt) }
		off := float32(0)
		if k >= count {
			off = 0.5
		}
		at := start + mvTau*(float32(k)+off)/float32(count)
		reach := icReach + 0.04*float32(count-3) + 0.08*r(1)
		high := float32(1)
		if k%2 != 0 {
			high = -1
		}
		orb.base = icV3{reach * mvCos(at), high * (0.06 + 0.12*r(2)), reach * mvSin(at)}
		orb.amp = icV3{0.08 + 0.08*r(3), 0.05 + 0.07*r(4), 0.08 + 0.08*r(5)}
		orb.pace = icV3{1.0 + float32((h>>20)%3), 1.0 + float32((h>>22)%3), 1.0 + float32((h>>24)%3)}
		orb.phase = icV3{mvTau * r(6), mvTau * r(7), mvTau * r(8)}
		tip := icAxisTip * (0.3 + 0.7*r(9))
		side := mvTau * r(10)
		orb.axis = icV3{mvSin(tip) * mvCos(side), mvCos(tip), mvSin(tip) * mvSin(side)}
		if (h>>28)&1 == 0 {
			orb.charge = 1
		} else {
			orb.charge = -1
		}
		hue := (first + way*icHueSlots[k]) % 7
		if hue < 0 {
			hue += 7
		}
		orb.hue = uint8(hue)
		orb.jets = icJetsLeast + int(h>>26)%(icJets-icJetsLeast+1)
		side0 := mvTau * r(11)
		for j := range orb.jets {
			band := (float32(j) + 0.5 + 0.4*(2.0*r(12+uint32(j))-1.0)) / float32(orb.jets)
			orb.tilt[j] = mvMix(icTiltLeast, icTiltMost, band)
			orb.side[j] = side0 + mvTau*0.618034*float32(j) + 0.6*r(100+uint32(j))
			orb.phase0[j] = mvTau * r(60+uint32(j))
			pick := r(50 + uint32(j))
			switch {
			case j == 0:
				orb.goes[j] = icGoesNext
			case j == 1:
				orb.goes[j] = icGoesBack
			case pick < 0.45:
				orb.goes[j] = icGoesHome
			case pick < 0.8:
				orb.goes[j] = icGoesNext
			default:
				orb.goes[j] = icGoesBack
			}
			orb.leave[j] = mvMix(icLeaveLeast, icLeaveMost, r(80+uint32(j)))
		}
	}
	return p
}

type icOrbsState struct {
	count  int
	center [icOrbs]icV3
	axis   [icOrbs]icV3
	shown  [icOrbs]float32
	charge [icOrbs]float32
	hue    [icOrbs]uint8
	was    [icOrbs]uint8
	jets   [icOrbs]icOrb
	spin   float32
	nozzle float32
	gyro   float32
	fan    float32
	swell  float32
	look   icV3
}

type icRole struct {
	home   int
	target int
	jet    int
	lean   float32
	speed  float32
	leave  float32
	hue    uint8
	hueTo  uint8
}

func icRoleOf(i, count int, orbs *icOrbsState, blend float32) icRole {
	h := mvHash2(uint32(i), 0x10c5)
	home := int(icSlots[count-3][int(h)%icLanes])
	jets := &orbs.jets[home]
	nJets := max(min(jets.jets, icJets), 1)
	jet := int(h>>18) % nJets
	target := home
	switch jets.goes[jet] {
	case icGoesNext:
		target = (home + 1) % count
	case icGoesBack:
		target = (home + count - 1) % count
	}
	useNew := mvUnit(h^0x77e1) < blend
	pick := func(k int) uint8 {
		if useNew {
			return orbs.hue[k]
		}
		return orbs.was[k]
	}
	return icRole{
		home:   home,
		target: target,
		jet:    jet,
		lean:   icBell(h^0x2b2b, (h>>8)^0x5d, (h>>16)^0xa3),
		speed:  icSpeed * orbs.swell * (1.0 + icSpeedSprd*(mvUnit(h^0x3c3c)-0.5)),
		leave:  jets.leave[jet] + icLeaveSprd*(mvUnit(h^0x4d4d)-0.5)*2.0,
		hue:    pick(home),
		hueTo:  pick(target),
	}
}

type icView struct {
	cx     float32
	cy     float32
	focal  float32
	yawC   float32
	yawS   float32
	pitchC float32
	pitchS float32
	look   icV3
}

func (v *icView) project(p icV3) (bx, by, depth float32, ok bool) {
	q := icSub(p, v.look)
	x := v.yawC*q[0] - v.yawS*q[2]
	z := v.yawS*q[0] + v.yawC*q[2]
	up := v.pitchC*q[1] + v.pitchS*z
	depth = icDist + v.pitchC*z - v.pitchS*q[1]
	if depth < icNear {
		return 0, 0, 0, false
	}
	k := v.focal / depth
	return v.cx + x*k, v.cy - up*k, depth, true
}

type icBuffer struct {
	cell [icBufSize]uint16
	bw   int
	bh   int
}

func (b *icBuffer) splat(x, y float32, e uint32, hue uint16) {
	if !(x >= 0 && y >= 0) {
		return
	}
	ix, iy := int(x), int(y)
	if ix >= b.bw || iy >= b.bh {
		return
	}
	at := iy*b.bw + ix
	was := b.cell[at]
	sum := min(uint32(was&icLightMax)+e, uint32(icLightMax))
	tint := was & ^icLightMax
	if e*4 >= sum {
		tint = hue << icHueShift
	}
	b.cell[at] = tint | uint16(sum)
}

func (b *icBuffer) segment(ax, ay, bx, by, e float32, hue uint8) {
	dx, dy := bx-ax, by-ay
	long := mvAbs(dx)
	if ay2 := mvAbs(dy); ay2 > long {
		long = ay2
	}
	points := min(int(long)+1, 64)
	part := float32(1.0) / float32(points)
	each := uint32(e*part + 0.5)
	if each == 0 {
		return
	}
	h16 := uint16(hue)
	for j := 1; j <= points; j++ {
		t := float32(j) * part
		b.splat(ax+dx*t, ay+dy*t, each, h16)
	}
}

func (b *icBuffer) fade(keep, salt uint32) {
	r := mvHash(salt) | 1
	limit := b.bw * b.bh
	for idx := range limit {
		r ^= r << 13
		r ^= r >> 17
		r ^= r << 5
		c := b.cell[idx]
		l := (uint32(c&icLightMax)*keep + (r & 0xffff)) >> 16
		b.cell[idx] = (c & ^icLightMax) | uint16(l)
	}
}

func (b *icBuffer) clear() {
	clear(b.cell[:])
}

type icRun struct {
	orbs    *icOrbsState
	view    *icView
	count   int
	blend   float32
	steps   int
	h       float32
	kick    [icRunSteps]float32
	wave    uint32
	share   float32
	keep    [icRunSteps]float32
	light   float32
	clock   float32
	drift   [3]float32
	flare   [icOrbs]float32
	flaring bool
	burst   int // -1 for none
	tick    uint32
}

type icFelt struct {
	acc     icV3
	near    float32
	nearest int
	out     icV3
	toHome  float32
	toEnd   float32
	glow    float32
}

func icDriftAt(run *icRun, x icV3) icV3 {
	p := run.drift
	return icV3{
		mvSin(icDriftWave*(x[1]+0.6*x[2])+p[0]) * icDrift,
		mvSin(icDriftWave*(x[2]-0.7*x[0])+p[1]) * icDrift,
		mvSin(icDriftWave*(x[0]+0.5*x[1])+p[2]) * icDrift,
	}
}

func icFeel(run *icRun, role icRole, x, v icV3, age float32, driftV icV3) icFelt {
	orbs := run.orbs
	felt := icFelt{
		near:    1e30,
		nearest: role.home,
		out:     icV3{0, 1, 0},
		toHome:  1,
		toEnd:   1,
		glow:    1,
	}
	var home, end, magnet icV3
	n := min(orbs.count, icOrbs)
	for k := range n {
		shown := orbs.shown[k]
		if shown <= 0 {
			continue
		}
		d := icSub(x, orbs.center[k])
		r2 := icDot(d, d)
		if r2 < felt.near {
			felt.near, felt.nearest, felt.out = r2, k, d
		}
		if k == role.home {
			felt.toHome, home = r2, d
		}
		if k == role.target {
			felt.toEnd, end = r2, d
		}
		magnet = icAdd(magnet, orbs.axis[k], orbs.charge[k]*shown*icCurl2/(r2+icCurl2))
		if run.flaring {
			reach := icFlareReach2
			if k == role.home {
				reach = icFlareHome2
			}
			felt.glow += icFlareLight * run.flare[k] * reach / (reach + r2)
		}
	}
	goT := float32(0)
	if role.target != role.home {
		goT = mvSmooth(role.leave, role.leave+icCrossTime, age)
	}
	acc := icScale(home, -icPull*(1.0-goT)*orbs.shown[role.home]/mvSqrt(felt.toHome+icSoft2))
	speed := mvSqrt(icDot(v, v))
	if speed < 0.05 {
		speed = 0.05
	}
	if goT > 0 {
		toEnd := mvSqrt(felt.toEnd + icSoft2)
		acc = icAdd(acc, end, -icPull*goT*orbs.shown[role.target]/toEnd)
		turnRate := 4.0 * goT * (1.0 - goT) * (1.0 / icSteer)
		acc = icAdd(icAdd(acc, end, -turnRate*speed/toEnd), v, -turnRate)
		minD2 := min(felt.toHome, felt.toEnd)
		felt.glow *= 1.0 + icBridgeLit*goT*mvSmooth(icBridgeFr2, icBridgeTo2, minD2)
	}
	acc = icAdd(acc, v, (role.speed/speed-1.0)*(1.0/icCruise))
	acc = icAdd(acc, icCross(v, magnet), orbs.gyro)
	felt.acc = icAdd(acc, driftV, 1.0)
	return felt
}

func icLifeOf(i int) float32 {
	return icLife * (1.0 + icLifeSprd*(mvUnit(mvHash(uint32(i)^0x11fe))-0.5))
}

func icPacketVal(role icRole, launch float32) float32 {
	phase := launch*(1.0/icPacket) + mvUnit(mvHash(uint32(role.home*icJets+role.jet)^0x9a9a))
	x := mvAbs(phase-mvFloor(phase)-0.5) * 2.0
	return icPacketBase + (1.0-icPacketBase)*(1.0-mvSmooth(0, icPacketWidth, x))
}

func icLaunch(orbs *icOrbsState, role icRole, i int, salt uint32) (icV3, icV3, float32) {
	h := mvHash2(uint32(i)^0x5a17, salt)
	k := role.home
	axis := orbs.axis[k]
	jets := &orbs.jets[k]
	j := min(role.jet, icJets-1)
	e1 := icUnitVec(icCross(axis, icV3{0, 0, 1}))
	e2 := icCross(axis, e1)
	tilt := jets.tilt[j] + orbs.fan*role.lean
	side := jets.side[j] + orbs.spin*orbs.charge[k]
	toward := icAdd(icScale(e1, mvCos(side)), e2, mvSin(side))
	normal := icAdd(icScale(axis, mvCos(tilt)), toward, mvSin(tilt))
	w := icCross(axis, toward)
	p := icCross(normal, w)
	at := jets.phase0[j] + orbs.nozzle + icNozzleSprd*(mvUnit(h)-0.5)*2.0
	u := icAdd(icScale(w, mvCos(at)), p, mvSin(at))
	along := icScale(icCross(normal, u), orbs.charge[k])
	radius := role.speed * role.speed * (1.0 / icPull) * (icStart + icStartSprd*icBell(h>>3, h>>11, h>>19))
	dir := icUnitVec(icAdd(along, u, icOut))
	return icAdd(orbs.center[k], u, radius), icScale(dir, role.speed), icLifeOf(i)
}

func icFly(run *icRun, i int, x, v *icV3, left *float32, from int, buf *icBuffer) {
	role := icRoleOf(i, run.count, run.orbs, run.blend)
	h := run.h
	view := run.view
	life := icLifeOf(i)
	start := run.clock + float32(from)*h
	if run.burst == role.home && mvUnit(mvHash2(uint32(i), 0xb0b5)) < icBurstShare {
		*x, *v, *left = icLaunch(run.orbs, role, i, run.tick^0xb0b5)
	}
	shine := icPacketVal(role, start-(life-*left))
	turnAt := 0.35 + 0.3*mvUnit(mvHash(uint32(i)^0x4e4e))
	fading := run.orbs.shown[role.home]

	var lastX, lastY float32
	var lastOK bool
	if buf != nil {
		lastX, lastY, _, lastOK = view.project(*x)
	}
	kicked := mvUnit(mvHash2(uint32(i)^0x6c6c, run.wave)) < run.share
	wave := icDriftAt(run, *x)

	for s := from; s < run.steps; s++ {
		felt := icFeel(run, role, *x, *v, life-*left, wave)
		was := *x
		*v = icAdd(*v, felt.acc, h)
		kick := run.kick[s]
		if kicked && kick > 0 {
			r := mvSqrt(felt.near)
			if r < 1e-3 {
				r = 1e-3
			}
			speed := mvSqrt(icDot(*v, *v))
			if speed < 1e-3 {
				speed = 1e-3
			}
			way := icUnitVec(icAdd(icScale(felt.out, icKickOut/r), *v, 1.0/speed))
			*v = icAdd(*v, way, kick*icKickReach2/(icKickReach2+felt.near))
			if *left > icSparkLife {
				*left = icSparkLife
			}
		}
		*x = icAdd(*x, *v, h)
		*left -= h
		awayVec := icSub(*x, run.orbs.look)
		away := icDot(awayVec, awayVec)
		taken := felt.near < icCapture2 && felt.nearest != role.home
		if taken || away > icFar*icFar || *left <= 0 {
			*x, *v, *left = icLaunch(run.orbs, role, i, run.tick+uint32(s))
			shine = icPacketVal(role, start+float32(s+1-from)*h)
			if buf != nil {
				lastX, lastY, _, lastOK = view.project(*x)
			}
			continue
		}
		if buf == nil {
			continue
		}
		bx, by, bz, seenOK := view.project(*x)
		if lastOK && seenOK {
			moved := icSub(*x, was)
			speed := mvSqrt(icDot(moved, moved)) * (1.0 / (icSpeedRef * h))
			var pace float32
			if speed > 1.0 {
				over := speed - icStreakFrom
				if over < 0 {
					over = 0
				}
				pace = speed * (1.0 + icStreak*over)
			} else {
				pace = 0.5 + 0.5*speed
			}
			near := mvClamp(1.0+(icDist-bz)*icDepthLight, icNearLeast, icNearMost)
			end := mvSmooth(0, icEnd, *left) * mvSmooth(icFar*icFar, icEdge*icEdge, away)
			e := run.light * pace * near * felt.glow * end * shine * fading * run.keep[s]
			t := mvSmooth(0.25, 0.75, felt.toHome/(felt.toHome+felt.toEnd))
			hue := role.hue
			if t > turnAt {
				hue = role.hueTo
			}
			buf.segment(lastX, lastY, bx, by, e, hue)
		}
		lastX, lastY, lastOK = bx, by, seenOK
	}
}

type icHalo struct {
	col   float32
	row   float32
	core  float32
	ring  float32
	soft  float32
	reach float32
	power float32
	hue   uint8
	was   uint8
	on    bool
}

type icColEntry struct {
	a      uint16
	b      uint16
	f      uint16
	inside bool
}

type ionCloudEngine struct {
	pos         [icIons]icV3
	vel         [icIons]icV3
	left        [icIons]float32
	buffer      icBuffer
	cols        int
	rows        int
	scale       float32
	originX     float32
	originY     float32
	plan        icPlan
	old         icPlan
	sinceChange float32
	planTimer   float32
	planBeats   int
	live        int
	fresh       bool
	steps       uint32
	now         int
	kicks       [icMostSteps]float32
	carry       float32
	drive       float32
	blast       float32
	wave        uint32
	share       float32
	held        float32
	clock       float32
	loud        float32
	mids        float32
	treble      float32
	flare       [icOrbs]float32
	burst       int
	nextFlare   int
	sinceFlare  float32
	yaw         float32
	tilt        float32
	drift       float32
	precess     float32
	spin        float32
	nozzle      float32
	noise       float32
	spark       float32
	glint       uint32
	glintPart   float32
	glintNew    bool
	light       bool
	started     bool
	colTable    [icTableSize]icColEntry
}

func newIonCloudEngine() *ionCloudEngine {
	e := &ionCloudEngine{
		scale:       1.0,
		sinceChange: icBlend,
		fresh:       true,
		burst:       -1,
		sinceFlare:  1.0,
	}
	e.buffer.bw = 1
	e.buffer.bh = 1
	p := icMakePlan(0x2f91c4a7)
	e.plan = p
	e.old = p
	return e
}

func (e *ionCloudEngine) resize(_, _ int) {}

func (e *ionCloudEngine) blend() float32 {
	return mvSmooth(0, icBlend, e.sinceChange)
}

func (e *ionCloudEngine) pace() float32 {
	return icPaceRest + icPaceLoud*e.loud
}

func (e *ionCloudEngine) gain() float32 {
	_, _, _, stSize := icStage(e.cols, e.rows)
	size := stSize / e.scale / icScaleRef
	ions := float32(icIonsFor(e.cols, e.rows)) / float32(icIons)
	return icShine * (icGainRest + icGainLoud*e.loud) * size * size / (ions * icPacketMean)
}

func (e *ionCloudEngine) orbs() icOrbsState {
	t := e.blend()
	orbs := icOrbsState{
		count:  max(e.plan.count, e.old.count),
		jets:   e.plan.orbs,
		spin:   e.spin,
		nozzle: e.nozzle,
		gyro:   icGyroRest + icGyroMids*e.mids,
		fan:    icFanRest + icFanMids*e.mids,
		swell:  1.0 + icSpeedMids*e.mids,
	}
	var weight float32
	for k := range icOrbs {
		nw, od := &e.plan.orbs[k], &e.old.orbs[k]
		now, was := k < e.plan.count, k < e.old.count
		var at, axis icV3
		var shown float32
		switch {
		case was && now:
			at = icLerp(od.at(e.drift), nw.at(e.drift), t)
			axis = icLerp(od.axis, nw.axis, t)
			shown = 1.0
		case !was && now:
			at = nw.at(e.drift)
			axis = nw.axis
			shown = t
		case was && !now:
			at = od.at(e.drift)
			axis = od.axis
			shown = 1.0 - t
		default:
			at = nw.at(e.drift)
			axis = nw.axis
			shown = 0
		}
		kTurn := float32(1 + k%2)
		axis = icUnitVec(icRotate(axis, icV3{0, 1, 0}, mvCos(e.precess*kTurn), mvSin(e.precess*kTurn)))
		orbs.center[k] = at
		orbs.axis[k] = axis
		orbs.shown[k] = shown
		if now {
			orbs.charge[k] = nw.charge
			orbs.hue[k] = nw.hue
		} else {
			orbs.charge[k] = od.charge
			orbs.hue[k] = od.hue
			orbs.jets[k] = *od
		}
		if was {
			orbs.was[k] = od.hue
		} else {
			orbs.was[k] = orbs.hue[k]
		}
		orbs.look = icAdd(orbs.look, at, shown)
		weight += shown
	}
	if weight < 0.01 {
		weight = 0.01
	}
	orbs.look = icScale(orbs.look, 1.0/weight)
	return orbs
}

func (e *ionCloudEngine) view(orbs *icOrbsState) icView {
	free, middle, across, size := icStage(e.cols, e.rows)
	pitch := icPitch + icPitchSwing*mvSin(e.tilt)
	inv := 1.0 / e.scale
	return icView{
		cx:     (float32(e.cols)*across - e.originX) * inv,
		cy:     (free*middle - e.originY) * inv,
		focal:  size * icDist * inv,
		yawC:   mvCos(e.yaw),
		yawS:   mvSin(e.yaw),
		pitchC: mvCos(pitch),
		pitchS: mvSin(pitch),
		look:   orbs.look,
	}
}

func (e *ionCloudEngine) toField(x, y float32) (float32, float32) {
	return x*e.scale + e.originX, y*e.scale + e.originY
}

func (e *ionCloudEngine) fit(cols, rows int) {
	if cols == e.cols && rows == e.rows {
		return
	}
	free, middle, across, size := icStage(cols, rows)
	w, h := float32(cols), float32(rows)
	if cols*rows > icBufSize {
		w = max(min(w, icBoxCols*size), 1.0)
		h = max(min(h, icBoxRows*size), 1.0)
	}
	side := func(n, s float32) int {
		x := n / s
		whole := mvFloor(x)
		v := int(whole)
		if whole < x {
			v++
		}
		return max(v, 1)
	}
	s := max(mvSqrt(w*h/float32(icBufSize)), 1.0)
	for side(w, s)*side(h, s) > icBufSize {
		s *= 1.01
	}
	ox := mvClamp(float32(cols)*across-0.5*w, 0, float32(cols)-w)
	oy := mvClamp(free*middle-0.5*h, 0, float32(rows)-h)
	e.cols, e.rows, e.scale = cols, rows, s
	e.originX, e.originY = mvFloor(ox), mvFloor(oy)
	e.buffer.bw = side(w, s)
	e.buffer.bh = side(h, s)
	e.buffer.clear()
}

func (e *ionCloudEngine) begin(seed uint32) {
	e.plan = icMakePlan(seed)
	e.old = e.plan
	e.started = true
	e.nextFlare = 0
	e.sinceChange = icBlend
	e.fresh = true
}

func (e *ionCloudEngine) change(seed uint32) {
	e.old = e.plan
	e.plan = icMakePlan(seed)
	e.nextFlare %= e.plan.count
	e.sinceChange = 0
	e.planTimer = 0
	e.planBeats = 0
}

func (e *ionCloudEngine) active() int {
	most := icIonsFor(e.cols, e.rows)
	n := int(float32(most) * (icActiveRest + icActiveLoud*e.loud))
	return max(min(n, most), 1)
}

func (e *ionCloudEngine) step(in *musicVisInput) {
	if !e.started {
		e.begin(0x2f91c4a7)
	}
	dt := mvClamp(in.dt, 0, icLongest)
	ease := func(rate float32) float32 { return 1.0 - icDecay(dt*rate) }

	n := in.bands
	mean := func(from, to int) float32 {
		if from >= to {
			return 0
		}
		var sum float32
		for idx := from; idx < to; idx++ {
			sum += in.levels[idx]
		}
		return sum / float32(to-from)
	}
	split := min(max(n*icBassShare/100, 1), n)
	bassRaw := mean(0, split)
	midsRaw := mean(split, n/2)
	trebleRaw := mean(n/2, n)

	e.loud += (mvClamp(in.loudness, 0, 1) - e.loud) * ease(icLoudRate)
	mids := mvClamp(midsRaw*icMidsGain, 0, 1)
	midsRate := icMidsFall
	if mids > e.mids {
		midsRate = icMidsRise
	}
	e.mids += (mids - e.mids) * ease(midsRate)
	e.treble += (mvClamp(trebleRaw*icTrebleGain, 0, 1) - e.treble) * ease(icTrebleRate)

	bass := mvClamp(bassRaw*icBassGain, 0, 1)
	rise := max(bass-e.held-icJitter*dt, 0)
	e.held = max(e.held-dt*icHeldFall, bass)
	if rise > 0 && e.drive < 0.1 {
		e.wave++
		e.share = 0
	}
	e.share = min(e.share+icKickShare*rise, icShareMost)
	e.drive = min(e.drive+icKick*rise, icKickMost)

	pace := e.pace()
	spin := icSpinRest + icSpinLoud*e.loud
	e.yaw = icTurn(e.yaw, dt*(icYawRest+icYawLoud*e.loud))
	e.tilt = icTurn(e.tilt, dt*icTiltRate)
	e.drift = icTurn(e.drift, dt*(icDriftRest+icDriftLoud*e.loud))
	e.precess = icTurn(e.precess, dt*icPrecess)
	e.spin = icTurn(e.spin, dt*spin)
	e.nozzle = icTurn(e.nozzle, dt*icNozzle*pace)
	e.noise = icTurn(e.noise, dt*icDriftRate*pace)
	e.sinceChange = min(e.sinceChange+dt, icBlend)

	for k := range icOrbs {
		e.flare[k] = max(e.flare[k]-dt/icFlareTime, 0)
	}
	e.sinceFlare = min(e.sinceFlare+dt, 1.0)
	e.burst = -1
	if in.beat && e.sinceFlare >= icFlareGap {
		k := e.nextFlare % e.plan.count
		e.flare[k] = 1.0
		e.burst = k
		e.nextFlare = (k + 1) % e.plan.count
		e.sinceFlare = 0
		e.planBeats++
	}

	e.planTimer += dt
	if e.sinceChange >= icBlend && (e.planBeats >= 32 || e.planTimer >= 45.0) {
		e.change(mvHash(e.plan.seed ^ 0x9e3779b9))
	}

	e.spark = min(e.treble*icSpark/icGlintRate, 1.0)
	e.glintPart += dt * icGlintRate
	if dt > 0 {
		e.glintNew = false
	}
	for e.glintPart >= 1.0 {
		e.glintPart -= 1.0
		e.glint++
		e.glintNew = true
	}

	e.carry += dt
	e.now = 0
	fall := icDecay(icStep / icBurstFall)
	for e.carry >= icStep && e.now < icMostSteps {
		e.carry -= icStep
		give := e.drive * min(icStep/icPushTime, 1.0)
		e.drive -= give
		e.kicks[e.now] = give
		e.blast = min(e.blast*fall+give*(1.0/icKick), 1.0)
		e.now++
	}
	if e.carry > icStep {
		e.carry = icStep
	}
}

func (e *ionCloudEngine) quiet(orbs *icOrbsState, view *icView, steps int, h float32) icRun {
	flaring := false
	for k := range icOrbs {
		if e.flare[k] > 0 {
			flaring = true
			break
		}
	}
	run := icRun{
		orbs:    orbs,
		view:    view,
		count:   e.plan.count,
		blend:   e.blend(),
		steps:   steps,
		h:       h,
		wave:    e.wave,
		share:   e.share,
		clock:   e.clock,
		drift:   [3]float32{e.noise, e.noise*2.0 + 1.3, mvTau - e.noise + 2.1},
		flare:   e.flare,
		flaring: flaring,
		burst:   -1,
		tick:    e.steps,
	}
	for s := range icRunSteps {
		run.keep[s] = 1.0
	}
	return run
}

func (e *ionCloudEngine) warm(orbs *icOrbsState, from int) {
	view := e.view(orbs)
	run := e.quiet(orbs, &view, icWarmSteps, icWarmStep)
	for i := from; i < e.live; i++ {
		r := icRoleOf(i, run.count, orbs, run.blend)
		e.pos[i], e.vel[i], e.left[i] = icLaunch(orbs, r, i, mvHash(uint32(i)^0x3a3a))
		wait := int(mvUnit(mvHash(uint32(i)^0x7e57)) * float32(icWarmSteps))
		icFly(&run, i, &e.pos[i], &e.vel[i], &e.left[i], wait, nil)
	}
}

func (e *ionCloudEngine) halos(orbs *icOrbsState, view *icView) [icOrbs]icHalo {
	var halos [icOrbs]icHalo
	s := e.scale
	for k := range orbs.count {
		shown := orbs.shown[k]
		if shown < 0.02 {
			continue
		}
		bx, by, depth, ok := view.project(orbs.center[k])
		if !ok {
			continue
		}
		flare := e.flare[k]
		cells := view.focal * s / depth
		core := max(cells*(icCoreRest+icCoreLoud*e.loud+icCoreFlare*flare)*shown, icCoreLeast*shown)
		ring := float32(0)
		if core >= icRingLeast {
			ring = core + icRing
		}
		radius := max(cells*icHaloRadius*(1.0+icHaloBlast*e.blast+icHaloFlare*flare)*shown, 1.0)
		ground := float32(1.0)
		if e.light {
			ground = icLightHalo
		}
		power := ground * shown * (icHaloRest + icHaloLoud*e.loud + icHaloFlareLight*flare)
		reach := radius * icHaloReach
		col, row := e.toField(bx, by)
		halos[k] = icHalo{
			col:   col,
			row:   row,
			core:  core * core,
			ring:  ring * ring,
			soft:  radius * radius,
			reach: reach * reach,
			power: power,
			hue:   orbs.hue[k],
			was:   orbs.was[k],
			on:    true,
		}
	}
	return halos
}

func (e *ionCloudEngine) topFadeRows(rows int) float32 {
	return min(icTopFade, float32(rows)*0.12)
}

func (e *ionCloudEngine) shine(orbs *icOrbsState, view *icView, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	bw, bh := e.buffer.bw, e.buffer.bh
	buf := &e.buffer.cell
	halos := e.halos(orbs, view)
	blend := e.blend()
	inv := 1.0 / e.scale

	place := func(n int, origin float32, most int) (int, int, uint32, bool) {
		at := (float32(n)+0.5-origin)*inv - 0.5
		inside := at > -1.0 && at < float32(most)
		b := mvClamp(at, 0, float32(most-1))
		i := int(b)
		i1 := min(i+1, most-1)
		return i, i1, uint32((b - float32(i)) * 256.0), inside
	}

	tableLim := min(cols, icTableSize)
	for col := range tableLim {
		a, b, f, inside := place(col, e.originX, bw)
		e.colTable[col] = icColEntry{a: uint16(a), b: uint16(b), f: uint16(f), inside: inside}
	}

	star := mvSmooth(icStarFrom, icStarTo, e.loud)
	top := float32(2.0)
	if !e.light {
		top = 2.0 + star
	}
	topFade := e.topFadeRows(rows)

	for row := range rows {
		iy, iy1, fy, rowIn := place(row, e.originY, bh)
		r0, r1 := iy*bw, iy1*bw
		y := float32(row) + 0.5
		edge := float32(1.0)
		if topFade > 0 {
			edge = mvSmooth(0, topFade, y)
		}

		var near [icOrbs]int
		liveHalos := 0
		for n := range icOrbs {
			if halos[n].on {
				dy := y - halos[n].row
				if dy*dy < halos[n].reach {
					near[liveHalos] = n
					liveHalos++
				}
			}
		}

		rowOff := row * cols
		for col := range cols {
			canvas.cells[rowOff+col] = mvInkGround
			var ix, ix1 int
			var fx uint32
			var colIn bool
			if col < icTableSize {
				ent := e.colTable[col]
				ix, ix1, fx, colIn = int(ent.a), int(ent.b), uint32(ent.f), ent.inside
			} else {
				ix, ix1, fx, colIn = place(col, e.originX, bw)
			}
			var a, b, c, d uint16
			if rowIn && colIn {
				a = buf[r0+ix] & icLightMax
				b = buf[r0+ix1] & icLightMax
				c = buf[r1+ix] & icLightMax
				d = buf[r1+ix1] & icLightMax
			}
			if (a|b|c|d) == 0 && liveHalos == 0 {
				continue
			}
			upper := uint32(a)*(256-fx) + uint32(b)*fx
			lower := uint32(c)*(256-fx) + uint32(d)*fx
			trail := float32((upper*(256-fy)+lower*fy)>>16) * edge

			x := float32(col) + 0.5
			var haloVal, most float32
			owner := 0
			inStar := -1
			inRing := false
			for idx := range liveHalos {
				n := near[idx]
				o := &halos[n]
				d2 := (x-o.col)*(x-o.col) + (y-o.row)*(y-o.row)
				if d2 < o.core {
					inStar = n
				} else if d2 < o.ring {
					inRing = true
				} else if d2 < o.reach {
					fall := 1.0 - d2/o.reach
					l := o.power * o.soft / (o.soft + d2) * fall * fall
					haloVal += l
					if l > most {
						most, owner = l, n
					}
				}
			}

			bayerVal := mvBayer(col, row)
			pickHue := func(o *icHalo) uint8 {
				if blend >= 1.0 || bayerVal < blend {
					return o.hue
				}
				return o.was
			}
			if inStar >= 0 {
				if star > bayerVal {
					canvas.cells[rowOff+col] = mvInkCrest
				} else {
					canvas.cells[rowOff+col] = mvInkRed + min(pickHue(&halos[inStar]), 6)
				}
				continue
			}
			if inRing {
				continue
			}
			total := trail + haloVal
			level := min(icTopX*total/(total+icKnee), top)
			if level < icLeastX {
				continue
			}
			var at uint8
			if most > trail {
				at = pickHue(&halos[owner])
			} else {
				k, l := r0+ix, a
				if b > l {
					k, l = r0+ix1, b
				}
				if c > l {
					k, l = r1+ix, c
				}
				if d > l {
					k = r1 + ix1
				}
				at = uint8(buf[k] >> icHueShift)
			}
			whole := mvFloor(level)
			part := mvClamp((level-whole-0.5)*icDitherSlope+0.5, 0, 1)
			step := int(whole)
			if part > bayerVal {
				step++
			}
			hue := mvInkRed + min(at, 6)
			switch step {
			case 0:
				canvas.cells[rowOff+col] = mvInkGround
			case 1:
				canvas.cells[rowOff+col] = mvInkDimOf(hue)
			case 2:
				canvas.cells[rowOff+col] = hue
			default:
				canvas.cells[rowOff+col] = mvInkCrest
			}
		}
	}
}

func (e *ionCloudEngine) sparkle(view *icView, canvas *musicVisCanvas) {
	if e.spark <= 0 || !e.glintNew {
		return
	}
	limit := uint32(e.spark * float32(0xffffffff))
	cross := canvas.cols >= icGlintCols && !e.light
	topFade := e.topFadeRows(canvas.rows)
	for i := range e.live {
		if mvHash2(uint32(i)^0x5a5a, e.glint) >= limit {
			continue
		}
		bx, by, depth, ok := view.project(e.pos[i])
		if !ok {
			continue
		}
		fx, fy := e.toField(bx, by)
		if depth > icDist || fy < topFade {
			continue
		}
		col, row := int(fx), int(fy)
		canvas.set(col, row, mvInkCrest)
		if cross {
			canvas.set(col-1, row, mvInkCrest)
			canvas.set(col+1, row, mvInkCrest)
			canvas.set(col, row-1, mvInkCrest)
			canvas.set(col, row+1, mvInkCrest)
		}
	}
}

func (e *ionCloudEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	e.light = in.light
	e.step(in)
	if cols == 0 || rows == 0 {
		return
	}
	e.fit(cols, rows)
	orbs := e.orbs()
	live := e.active()
	if e.fresh {
		e.live = live
		e.warm(&orbs, 0)
		e.fresh = false
	} else if live > e.live {
		from, count, blend := e.live, e.plan.count, e.blend()
		e.live = live
		for i := from; i < live; i++ {
			r := icRoleOf(i, count, &orbs, blend)
			e.pos[i], e.vel[i], e.left[i] = icLaunch(&orbs, r, i, e.steps^uint32(i))
		}
	} else {
		e.live = live
	}

	dt := mvClamp(in.dt, 0, icLongest)
	e.buffer.fade(uint32(icDecay(dt/icFade)*65536.0), e.steps)
	view := e.view(&orbs)
	pace := e.pace()
	run := e.quiet(&orbs, &view, e.now, icStep*pace)
	run.light = e.gain() * icStep * pace
	run.burst = e.burst
	for s := range e.now {
		run.kick[s] = e.kicks[s]
		run.keep[s] = icDecay(float32(e.now-1-s) * icStep / icFade)
	}
	for i := range e.live {
		icFly(&run, i, &e.pos[i], &e.vel[i], &e.left[i], 0, &e.buffer)
	}
	e.steps += uint32(e.now)
	clock := e.clock + float32(e.now)*run.h
	e.clock = clock - icPacket*mvFloor(clock*(1.0/icPacket))
	e.shine(&orbs, &view, canvas)
	e.sparkle(&view, canvas)
}

var newIonCloudDriver = newMusicVisDriver(func() musicVisEngine { return newIonCloudEngine() })
