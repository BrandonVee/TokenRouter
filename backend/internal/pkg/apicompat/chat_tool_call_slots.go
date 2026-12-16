package apicompat

// ChatToolCallSlots 记录一轮 Chat 流的工具调用位置。部分兼容上游省略 index，
// 通过 ID 区分并行调用，只有参数的后续分片属于最近一次调用。
type ChatToolCallSlots struct {
	byID  map[string]int
	ids   map[int]string
	order []int
	last  int
	next  int
}

// Resolve 优先使用上游显式索引，缺失时复用已知 ID 或分配空闲索引。
func (slots *ChatToolCallSlots) Resolve(call ChatToolCall) int {
	if slots.ids == nil {
		slots.ids = make(map[int]string)
		slots.byID = make(map[string]int)
	}
	idx := slots.last
	if call.Index != nil {
		idx = *call.Index
	} else if call.ID != "" {
		if existing, ok := slots.byID[call.ID]; ok {
			idx = existing
		} else if slots.ids[idx] != "" {
			idx = slots.next
		}
	}
	if _, exists := slots.ids[idx]; !exists {
		slots.order = append(slots.order, idx)
		slots.ids[idx] = ""
		for {
			if _, used := slots.ids[slots.next]; !used {
				break
			}
			slots.next++
		}
	}
	if call.ID != "" {
		if old := slots.ids[idx]; old != "" && old != call.ID {
			delete(slots.byID, old)
		}
		slots.byID[call.ID] = idx
		slots.ids[idx] = call.ID
	}
	slots.last = idx
	return idx
}
