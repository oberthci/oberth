package stepmodel

import "math"

func (u CPUUsage) Valid() bool {
	return u.CPUSeconds >= 0 && u.WallSeconds > 0 && !math.IsNaN(u.CPUSeconds) && !math.IsInf(u.CPUSeconds, 0) && !math.IsNaN(u.WallSeconds) && !math.IsInf(u.WallSeconds, 0) && !math.IsInf(u.CPUSeconds/u.WallSeconds, 0)
}
