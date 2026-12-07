// Package futoconnections 实现原 FUTO 的连接数发现协议与受限算术，不执行远端代码。
package futoconnections

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// expressionParser 只接受原整数、cores、四则运算和二元 min/max；position 是尚未消费的字节位置。
type expressionParser struct {
	text     string
	position int
	cores    float64
}

// evaluate 用 cores 计算 expression；语法错误、除零和溢出均返回错误，调用者按原策略回退 CPU 数。
func evaluate(expression string, cores int) (float64, error) {
	p := expressionParser{text: expression, cores: float64(cores)}
	value, err := p.expression()
	p.space()
	if err != nil || p.position != len(p.text) || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, errors.New("invalid connections expression")
	}
	return value, nil
}

// space 消费原 JavaScript 正则接受的空白；非 ASCII 字节由字符串前缀的 Unicode 解码识别。
func (p *expressionParser) space() {
	remaining := p.text[p.position:]
	trimmed := strings.TrimLeftFunc(remaining, func(r rune) bool {
		return r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == ' ' || r == '\u00a0' || r == '\u1680' || r >= '\u2000' && r <= '\u200a' || r == '\u2028' || r == '\u2029' || r == '\u202f' || r == '\u205f' || r == '\u3000' || r == '\ufeff'
	})
	p.position += len(remaining) - len(trimmed)
}

// take 消费一个已知符号 c，忽略前导空白；失败不改变后续有效 token。
func (p *expressionParser) take(c byte) bool {
	p.space()
	if p.position < len(p.text) && p.text[p.position] == c {
		p.position++
		return true
	}
	return false
}

// expression 按左结合求和/差，返回当前子表达式；不支持原语法没有的一元负号。
func (p *expressionParser) expression() (float64, error) {
	v, e := p.term()
	if e != nil {
		return 0, e
	}
	for {
		if p.take('+') {
			n, e := p.term()
			if e != nil {
				return 0, e
			}
			v += n
		} else if p.take('-') {
			n, e := p.term()
			if e != nil {
				return 0, e
			}
			v -= n
		} else {
			return v, nil
		}
	}
}

// term 按左结合求积/商，除零交给 evaluate 的有限数检查，与原 Number 运算保持一致。
func (p *expressionParser) term() (float64, error) {
	v, e := p.factor()
	if e != nil {
		return 0, e
	}
	for {
		if p.take('*') {
			n, e := p.factor()
			if e != nil {
				return 0, e
			}
			v *= n
		} else if p.take('/') {
			n, e := p.factor()
			if e != nil {
				return 0, e
			}
			v /= n
		} else {
			return v, nil
		}
	}
}

// factor 消费数字、括号、cores 或 min/max；不识别任意函数、属性访问或可执行源码。
func (p *expressionParser) factor() (float64, error) {
	p.space()
	if p.take('(') {
		v, e := p.expression()
		if e == nil && p.take(')') {
			return v, nil
		}
		return 0, errors.New("invalid parenthesized expression")
	}
	start := p.position
	for p.position < len(p.text) && p.text[p.position] >= '0' && p.text[p.position] <= '9' {
		p.position++
	}
	if p.position > start {
		v, _ := strconv.ParseFloat(p.text[start:p.position], 64)
		// 原 parseInt 的无限大中间值可能被 min 截断；只在完整表达式结束后检查有限值。
		return v, nil
	}
	for p.position < len(p.text) && p.text[p.position] >= 'a' && p.text[p.position] <= 'z' {
		p.position++
	}
	name := p.text[start:p.position]
	if name == "cores" {
		return p.cores, nil
	}
	if (name == "min" || name == "max") && p.take('(') {
		a, e := p.expression()
		if e != nil || !p.take(',') {
			return 0, errors.New("invalid function arguments")
		}
		b, e := p.expression()
		if e != nil || !p.take(')') {
			return 0, errors.New("invalid function arguments")
		}
		if name == "min" {
			return math.Min(a, b), nil
		}
		return math.Max(a, b), nil
	}
	return 0, errors.New("invalid expression token")
}
