package monitoring

import "math"

// BucketSpan defines a contiguous index range [Start, End) when downsampling.
type BucketSpan struct {
	Start int
	End   int
}

// PartitionBuckets divides n points evenly into target buckets.
func PartitionBuckets(n, target int) []BucketSpan {
	out := make([]BucketSpan, target)
	for i := range target {
		start := i * n / target
		end := (i + 1) * n / target
		if end <= start {
			end = start + 1
		}
		out[i] = BucketSpan{Start: start, End: end}
	}
	return out
}

// DownsampleTimes picks the final timestamp of each bucket.
func DownsampleTimes(times []int64, buckets []BucketSpan) []int64 {
	out := make([]int64, len(buckets))
	for i, b := range buckets {
		out[i] = times[b.End-1]
	}
	return out
}

// DownsampleAvg averages non-nil finite values within each bucket.
func DownsampleAvg(values []*float64, buckets []BucketSpan) []*float64 {
	out := make([]*float64, len(buckets))
	for i, b := range buckets {
		var sum float64
		var count int
		for j := b.Start; j < b.End; j++ {
			if v := values[j]; v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) {
				sum += *v
				count++
			}
		}
		if count > 0 {
			avg := sum / float64(count)
			out[i] = &avg
		}
	}
	return out
}

// DownsampleMax picks the maximum non-nil finite value within each bucket.
func DownsampleMax(values []*float64, buckets []BucketSpan) []*float64 {
	out := make([]*float64, len(buckets))
	for i, b := range buckets {
		var peak float64
		var has bool
		for j := b.Start; j < b.End; j++ {
			if v := values[j]; v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) {
				if !has || *v > peak {
					peak = *v
					has = true
				}
			}
		}
		if has {
			v := peak
			out[i] = &v
		}
	}
	return out
}
