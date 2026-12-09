package application

// workerPayloadTruthy 对已解码的作业 JSON 保留 JS 条件判断；空数组/对象为 true，不把未知扩展值当布尔 false。
func workerPayloadTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0
	default:
		return true
	}
}
