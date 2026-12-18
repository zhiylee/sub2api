package service

func recommendPromptCacheLegacyCompat(rounds [promptCacheProbeTurns][2]promptCacheProbeRound) string {
	const (
		maxShortInstructions = 32
		// 至少多出 128 token 才认为有较长的注入，与分词和简短包装的开销拉开距离。
		minExtraInstructions = 128
		// 少量边界差异可接受，丢掉约一个缓存块的命中就视为回退。
		maxFreshRegression = 64
	)

	for _, pair := range rounds {
		for _, row := range pair {
			if !row.OK || row.Rule != "reuse_developer" || !row.validAttribution || len(row.Items) == 0 ||
				row.Instructions == nil || row.CachedInstructions == nil {
				return "inconclusive"
			}
		}
		empty, short := pair[0], pair[1]
		// 两组发送相同的 developer 和对话。输入差异应来自上游统计的 instructions。
		if *empty.Instructions != *rounds[0][0].Instructions || *short.Instructions != *rounds[0][1].Instructions ||
			*empty.Input-*empty.Instructions != *short.Input-*short.Instructions {
			return "inconclusive"
		}
	}

	emptyInstructions, shortInstructions := *rounds[0][0].Instructions, *rounds[0][1].Instructions
	if shortInstructions == 0 || shortInstructions > maxShortInstructions {
		return "inconclusive"
	}
	if emptyInstructions-shortInstructions >= minExtraInstructions {
		return "enable"
	}
	if emptyInstructions != 0 {
		return "inconclusive"
	}
	// 前两次热请求应持续命中。容许少量未缓存 token 差异，避免把小幅波动当成回退。
	for turn := 1; turn < len(rounds); turn++ {
		empty, short := rounds[turn][0], rounds[turn][1]
		if *empty.Cached == 0 || *short.Cached == 0 ||
			*empty.Cached < *rounds[turn-1][0].Cached || *short.Cached < *rounds[turn-1][1].Cached ||
			(*empty.Input-*empty.Cached)-(*short.Input-*short.Cached) > maxFreshRegression {
			return "inconclusive"
		}
	}
	return "disable"
}
