package kafka

import (
	"context"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

func (c *Consumer) sampleLoop(ctx context.Context, g *kafkago.Generation, assignments []kafkago.PartitionAssignment) {
	interval := max(5*time.Second, c.cfg.NetworkTimeout)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		ready := c.sampleGroup(ctx, g)
		lag, available := c.sampleLag(ctx, assignments)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		if ctx.Err() != nil || c.status.State != ConsumerRunning {
			c.mu.Unlock()
			return
		}
		if ready {
			c.status.LastGroupOK = time.Now()
		} else {
			c.status.LastGroupOK = time.Time{}
		}
		c.status.Lag = lag
		c.status.LagAvailable = available
		c.status.LagSampledAt = time.Now()
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Consumer) sampleGroup(ctx context.Context, g *kafkago.Generation) bool {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.NetworkTimeout)
	defer cancel()
	if c.Ping(ctx) != nil {
		return false
	}
	response, err := c.client.DescribeGroups(ctx, &kafkago.DescribeGroupsRequest{GroupIDs: []string{c.cfg.Group}})
	if err != nil || response == nil {
		return false
	}
	for _, group := range response.Groups {
		if group.GroupID != c.cfg.Group || group.Error != nil || group.GroupState != "Stable" {
			continue
		}
		for _, member := range group.Members {
			if member.MemberID == g.MemberID && sameAssignment(g.Assignments[c.cfg.Topic], member.MemberAssignments.Topics, c.cfg.Topic) {
				return true
			}
		}
	}
	return false
}

func sameAssignment(expected []kafkago.PartitionAssignment, topics []kafkago.GroupMemberTopic, name string) bool {
	partitions := make(map[int]bool, len(expected))
	for _, a := range expected {
		partitions[a.ID] = true
	}
	count := 0
	for _, topic := range topics {
		if topic.Topic != name {
			return false
		}
		for _, partition := range topic.Partitions {
			if !partitions[partition] {
				return false
			}
			delete(partitions, partition)
			count++
		}
	}
	return count == len(expected) && len(partitions) == 0
}

// Lag is local assigned-partition log-end minus broker-confirmed next offset.
// Missing/expired/denied data is unavailable, not zero. No per-message probes.
func (c *Consumer) sampleLag(ctx context.Context, assignments []kafkago.PartitionAssignment) (int64, bool) {
	if len(assignments) == 0 {
		return 0, true
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.NetworkTimeout)
	defer cancel()
	ids := make([]int, 0, len(assignments))
	requests := make([]kafkago.OffsetRequest, 0, len(assignments))
	for _, a := range assignments {
		ids = append(ids, a.ID)
		requests = append(requests, kafkago.LastOffsetOf(a.ID))
	}
	offsets, err := c.client.OffsetFetch(ctx, &kafkago.OffsetFetchRequest{
		GroupID: c.cfg.Group, Topics: map[string][]int{c.cfg.Topic: ids},
	})
	if err != nil || offsets == nil || offsets.Error != nil {
		return 0, false
	}
	committed := make(map[int]int64, len(ids))
	for _, p := range offsets.Topics[c.cfg.Topic] {
		if p.Error != nil || p.CommittedOffset < 0 {
			return 0, false
		}
		committed[p.Partition] = p.CommittedOffset
	}
	if len(committed) != len(ids) {
		return 0, false
	}
	ends, err := c.client.ListOffsets(ctx, &kafkago.ListOffsetsRequest{
		Topics: map[string][]kafkago.OffsetRequest{c.cfg.Topic: requests},
	})
	if err != nil || ends == nil || len(ends.Topics[c.cfg.Topic]) != len(ids) {
		return 0, false
	}
	var lag int64
	for _, p := range ends.Topics[c.cfg.Topic] {
		offset, ok := committed[p.Partition]
		if !ok || p.Error != nil || p.LastOffset < offset {
			return 0, false
		}
		delete(committed, p.Partition)
		lag += p.LastOffset - offset
	}
	return lag, len(committed) == 0
}
