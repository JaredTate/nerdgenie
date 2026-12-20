package provider

import (
	"fmt"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// thinkFor is the level one call is made at. There are two places a level can
// come from and this is the only place they meet: the request carries the level
// the person chose with "/think" this session, and it wins; when it carries
// none, the level written on the model alias in config.toml stands. When
// ThinkCap is set, a thinking level above the cap is lowered to the cap, while
// off and empty are never raised.
// thinkUncapped resolves the session or alias think level without applying
// ThinkCap. Local llama-server models use this for reasoning_effort so token #5
// of Qwen4's prompt stays identical across working and tools-off calls.
func thinkUncapped(request contract.Request, alias contract.ModelAlias) contract.Think {
	if request.Think != contract.ThinkDefault {
		return request.Think
	}
	return alias.Think
}

func thinkFor(request contract.Request, alias contract.ModelAlias) contract.Think {
	level := thinkUncapped(request, alias)
	if request.ThinkCap != contract.ThinkDefault && asksForThinking(level) && thinkRank(level) > thinkRank(request.ThinkCap) {
		return request.ThinkCap
	}
	return level
}

// thinkRank orders thinking levels so ThinkCap can lower higher efforts without
// raising off or default.
func thinkRank(level contract.Think) int {
	switch level {
	case contract.ThinkLow:
		return 1
	case contract.ThinkMedium:
		return 2
	case contract.ThinkHigh:
		return 3
	case contract.ThinkXHigh:
		return 4
	case contract.ThinkMax:
		return 5
	default:
		return 0
	}
}

// CheckThink says whether one model can be asked to think at one level, and
// says what is wrong when it cannot. It is what the "/think" command asks
// before it changes anything, and what every provider in this package asks
// before it builds a call, so that the rules live in one place.
//
// There is one model-specific rule. The claude program has no way to switch its
// thinking off: with MAX_THINKING_TOKENS=0 in its environment and --effort high,
// version 2.1.259 still thought (319 and 379 thinking tokens on the same puzzle
// against 450 without the variable), so "off" is refused there by name rather
// than accepted and quietly ignored.
func CheckThink(alias contract.ModelAlias, level contract.Think) error {
	if !contract.KnownThink(level) {
		return fmt.Errorf("the model %q is asked to think at %q, and the levels are %s, so ask for one of those",
			alias.Name, level, contract.ThinkLevelsSentence())
	}
	if level == contract.ThinkOff && alias.Provider == contract.ProviderCommandLine && alias.Program == contract.ClaudeProgram {
		return fmt.Errorf("the %s program cannot switch its thinking off, so ask the model %q to think at %q instead of %q",
			contract.ClaudeProgram, alias.Name, contract.ThinkLow, contract.ThinkOff)
	}
	return nil
}

// EffectiveThink returns the active thinking level a model alias uses when no
// per-request override is set. A local loopback OpenAI-compatible server
// defaults to off when the alias leaves think empty, matching enable_thinking:
// false on the wire; every other model reports whatever its alias names.
func EffectiveThink(alias contract.ModelAlias) contract.Think {
	if alias.Think != contract.ThinkDefault {
		return alias.Think
	}
	if alias.Provider == contract.ProviderOpenAI && isLoopbackBaseAddress(alias.BaseAddress) {
		return contract.ThinkOff
	}
	return contract.ThinkDefault
}

// asksForThinking says whether a level asks the model to think at all, which is
// every level above off. The empty default asks for nothing, and a provider
// that has to say one way or the other treats it as it treated it before this
// setting existed.
func asksForThinking(level contract.Think) bool {
	return level != contract.ThinkDefault && level != contract.ThinkOff
}
