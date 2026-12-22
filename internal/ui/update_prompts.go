package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"
)

// An update's apply run asks for missing settings in machine prompts
// over its stdin (#375, ai/orbit#1573). A prompt for a field the launcher
// holds an answer for is answered from it at once, unseen; a prompt for
// any other field, or a held field asked again after a rejection, is
// collected in the console the way a configuration session's prompts are,
// the answer going to the same pipe while the engine waits for it.

// answerPrompt takes one whole line of the apply run's output. ok is
// false when it is not a prompt line, for handleStream to read as its
// own. Every prompt line goes through a promptSession: pipe while the
// launcher answers unseen, cfg.session while the person answers.
func (r engineRun) answerPrompt(text string) (_ engineRun, ok bool) {
	if r.answering {
		session, ok := r.cfg.session.applyLine(text)
		if !ok {
			return r, false
		}
		r.cfg.session = session
		if session.ended {
			r.pipe = session
			r.endPrompting()
		}
		return r, true
	}
	session, ok := r.pipe.applyLine(text)
	if !ok {
		return r, false
	}
	r.pipe = session
	field, _ := session.asking()
	if field == "" || r.state != runStreaming {
		// Not a question, or one asked while stopping, which the closed
		// pipe answers (beginStop).
		return r, true
	}
	if value, held := r.answers[field]; held && session.attempt() <= 1 {
		r.pipe, _, _ = session.submit(value, r.stdin)
		return r, true
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cfg = configCollect{stdin: r.stdin, ctx: ctx, cancel: cancel, origin: r.answers["APP_URL"], session: session}
	r.answering = true
	r.state = runConfigCollect
	return r, true
}

// endPrompting closes an in-console answer to an apply-run prompt and
// gives the screen back to the console. The prompt pipe stays open: the
// engine still owns it.
func (r *engineRun) endPrompting() {
	if !r.answering {
		return
	}
	if r.cfg.cancel != nil {
		r.cfg.cancel()
	}
	r.cfg.issuer.stop()
	r.cfg = configCollect{}
	r.answering = false
	if r.state == runConfigCollect {
		r.state = runStreaming
	}
}

// endPrompts closes the apply run's prompt pipe once the engine is done
// with it.
func (r *engineRun) endPrompts() {
	r.endPrompting()
	if r.stdin != nil {
		r.stdin.Close()
		r.stdin = nil
	}
}

// stopFromPrompt is Esc on an apply-run prompt: the engine is running,
// so leaving is its stop, as Ctrl-C on the console is (beginStop closes
// the pipe, the protocol's clean abort).
func (r engineRun) stopFromPrompt() (engineRun, tea.Cmd) {
	r.endPrompting()
	return r.beginStop()
}

// holdAnswer keeps an answer the plan run's collection gave, for the
// apply run's prompt for the same field (#375). The map is copied, never
// written in place: copies of the model share it.
func (r engineRun) holdAnswer(field, answer string) engineRun {
	if field == "" || !r.planHeld {
		return r
	}
	held := make(map[string]string, len(r.answers)+1)
	for k, v := range r.answers {
		held[k] = v
	}
	held[field] = answer
	r.answers = held
	return r
}
