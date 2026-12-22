// Package main 的小六壬核心算法，移植自 cyber_taoist（src/core/liuRen.js）。
//
// 起课规则：月上起日，日上起时——三个数字连续顺推，落宫即下一个数字的起点。
// 数字从 1 起（1 停在原地），超过 6 时按六循环。
package main

import "fmt"

// Tone 表示六神的吉凶倾向（对应原项目 tone: good / bad）。
type Tone string

const (
	ToneGood Tone = "good"
	ToneBad  Tone = "bad"
)

// Hexagram 表示一个掌诀（六神）及其在手掌上的位置。
type Hexagram struct {
	Key  string
	Tone Tone
	// Finger/Pos 仅用于展示层定位，不参与起课计算。
	Slot int
}

// Hexagrams 六神，顺序即掌诀顺序：大安 → 留连 → 速喜 → 赤口 → 小吉 → 空亡。
var Hexagrams = []Hexagram{
	{Key: "大安", Tone: ToneGood, Slot: 0},
	{Key: "留连", Tone: ToneBad, Slot: 1},
	{Key: "速喜", Tone: ToneGood, Slot: 2},
	{Key: "赤口", Tone: ToneBad, Slot: 3},
	{Key: "小吉", Tone: ToneGood, Slot: 4},
	{Key: "空亡", Tone: ToneBad, Slot: 5},
}

// NumHexagrams 六神数量。
const NumHexagrams = 6

// MaxInput 数字输入上限（与原项目一致）。
const MaxInput = 1000

// IsValidInput 数字是否为合法输入：1 ~ 1000 的整数。
func IsValidInput(value int) bool {
	return value >= 1 && value <= MaxInput
}

// StepsFor 从当前位置起数时需要前进的步数：数到 1 停在原地，之后按六循环。
// 与原项目一致：value 必须是 >= 1 的整数，否则返回错误（上限由 IsValidInput 约束）。
func StepsFor(value int) (int, error) {
	if value < 1 {
		return 0, fmt.Errorf("起卦数字必须是 1~%d 的整数，收到：%d", MaxInput, value)
	}
	return (value - 1) % NumHexagrams, nil
}

// HexagramFor 单个数字对应的六神（从大安起数）。
func HexagramFor(value int) (Hexagram, error) {
	steps, err := StepsFor(value)
	if err != nil {
		return Hexagram{}, err
	}
	return Hexagrams[steps], nil
}

// Divine 起课：按「月上起日，日上起时」连续顺推。
//
// 第一个数从大安（下标 0）起数，落宫即下一个数的起点，
// 返回每个数字的落宫下标（对应 Hexagrams 的顺序）。
func Divine(values []int) ([]int, error) {
	positions := make([]int, 0, len(values))
	position := 0
	for _, value := range values {
		steps, err := StepsFor(value)
		if err != nil {
			return nil, err
		}
		position = (position + steps) % NumHexagrams
		positions = append(positions, position)
	}
	return positions, nil
}
