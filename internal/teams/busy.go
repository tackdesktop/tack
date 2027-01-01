package teams

// Busy is whether something goes on that would end with the app: a huddle, or an
// answer Claude is writing.
func (b *Bridge) Busy() bool {
	b.agent.mu.Lock()
	writing := b.agent.cancel != nil
	b.agent.mu.Unlock()
	return writing || b.lines.any()
}
