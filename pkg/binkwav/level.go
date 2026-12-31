package binkwav

import "math"

func speechPower(pcm []int16, channels int) float64 {
	const silencePower = 32768 * 32768 * 0.00001
	window := rate / 20 * channels
	var powers []float64
	var loudest float64
	for start := 0; start < len(pcm); start += window {
		block := pcm[start:min(start+window, len(pcm))]
		var sum float64
		for _, sample := range block {
			value := float64(sample)
			sum += value * value
		}
		power := sum / float64(len(block))
		powers = append(powers, power)
		loudest = max(loudest, power)
	}
	gate := max(silencePower, loudest/1000)
	var sum float64
	var count int
	for _, power := range powers {
		if power >= gate {
			sum += power
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func matchVoiceLevel(pcm []int16, channels int, reference []int16, referenceChannels int) {
	sourcePower := speechPower(pcm, channels)
	targetPower := speechPower(reference, referenceChannels)
	if sourcePower == 0 || targetPower == 0 {
		return
	}
	// Bound makeup gain for outliers such as whispers and near-silent clips.
	gain := min(4, max(0.25, math.Sqrt(targetPower/sourcePower)))
	const ceiling = 29204 // -1 dBFS sample peak.
	const framesPerBlock = rate / 200
	blockSize := framesPerBlock * channels
	var gains []float64
	for start := 0; start < len(pcm); start += blockSize {
		peak := 0.0
		for _, sample := range pcm[start:min(start+blockSize, len(pcm))] {
			peak = max(peak, math.Abs(float64(sample)))
		}
		gains = append(gains, min(gain, ceiling/max(1, peak)))
	}
	// Anticipate the next block's peak and ease back over roughly 40 ms.
	from := gains[0]
	for i, limit := range gains {
		to := min(limit, from+(gain-from)/8)
		if i+1 < len(gains) {
			to = min(to, gains[i+1])
		}
		block := pcm[i*blockSize : min((i+1)*blockSize, len(pcm))]
		for j, sample := range block {
			fraction := float64(j/channels+1) / float64(len(block)/channels)
			pcm[i*blockSize+j] = int16(math.Round(float64(sample) * (from + (to-from)*fraction)))
		}
		from = to
	}
}
