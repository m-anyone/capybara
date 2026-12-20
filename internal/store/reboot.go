package store

import "time"

type RebootPlan struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
	Days    []int  `json:"days"`
}

func DefaultRebootPlan() RebootPlan {
	return RebootPlan{Time: "04:00", Days: []int{1, 2, 3, 4, 5, 6, 7}}
}

// 周一到周日分别对应最低的 7 位. 返回 0 表示日期列表为空或无效.
func (p RebootPlan) dayMask() int {
	mask := 0
	for _, day := range p.Days {
		if day < 1 || day > 7 {
			return 0
		}
		bit := 1 << (day - 1)
		if mask&bit != 0 {
			return 0
		}
		mask |= bit
	}
	return mask
}

func (p RebootPlan) Valid() bool {
	_, err := time.Parse("15:04", p.Time)
	return err == nil && len(p.Time) == 5 && p.dayMask() != 0
}

// cron 会将星期排序, 同一组生效日期可以来自不同顺序的备份.
func (p RebootPlan) Equal(other RebootPlan) bool {
	return p.Enabled == other.Enabled && p.Time == other.Time && p.dayMask() == other.dayMask()
}
