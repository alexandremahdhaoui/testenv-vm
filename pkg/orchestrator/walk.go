// Copyright 2026 Alexandre Mahdhaoui
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package orchestrator

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

type visit struct {
	resource  v1.ResourceRef
	done      chan struct{}
	lastNeed  *visit
	blockedBy *visit
	started   time.Time
	ended     time.Time
	skipped   bool
	failed    bool
}

func (d *DAG) walk(ctx context.Context, action string, act func(context.Context, *Node) error) []*visit {
	begin := time.Now()
	nodes := d.Nodes()
	visits := make(map[string]*visit, len(nodes))
	for _, node := range nodes {
		visits[nodeKey(node.Ref)] = &visit{resource: node.Ref, done: make(chan struct{})}
	}

	var running sync.WaitGroup
	for _, node := range nodes {
		running.Go(func() {
			v := visits[nodeKey(node.Ref)]
			defer close(v.done)
			v.waitFor(ctx, node.Dependencies, visits)
			v.started = time.Now()
			if v.blockedBy != nil || ctx.Err() != nil {
				v.skipped = true
				v.ended = v.started
				log.Printf("%s %s: does not start, %s", action, resourceLabel(v.resource), v.reasonOfSkip(ctx))
				return
			}
			log.Printf("%s %s: starts after %s%s", action, resourceLabel(v.resource), seconds(v.started.Sub(begin)), v.describeWait())
			err := act(ctx, node)
			v.ended = time.Now()
			v.failed = err != nil
			outcome := "done"
			if v.failed {
				outcome = "failed"
			}
			log.Printf("%s %s: %s in %s", action, resourceLabel(v.resource), outcome, seconds(v.ended.Sub(v.started)))
		})
	}
	running.Wait()

	ended := make([]*visit, 0, len(visits))
	for _, v := range visits {
		ended = append(ended, v)
	}
	slices.SortFunc(ended, func(a, b *visit) int { return a.ended.Compare(b.ended) })
	if len(ended) > 0 {
		log.Printf("%s: the longest path is %s, %s in total",
			action, describePath(ended[len(ended)-1]), seconds(ended[len(ended)-1].ended.Sub(begin)))
	}
	return ended
}

func (v *visit) waitFor(ctx context.Context, needs []v1.ResourceRef, visits map[string]*visit) {
	for _, need := range needs {
		needed := visits[nodeKey(need)]
		select {
		case <-needed.done:
		case <-ctx.Done():
			return
		}
		if v.lastNeed == nil || needed.ended.After(v.lastNeed.ended) {
			v.lastNeed = needed
		}
		if v.blockedBy == nil && (needed.failed || needed.skipped) {
			v.blockedBy = needed
		}
	}
}

func (v *visit) reasonOfSkip(ctx context.Context) string {
	if v.blockedBy != nil {
		return "it waited for " + resourceLabel(v.blockedBy.resource)
	}
	return context.Cause(ctx).Error()
}

func (v *visit) describeWait() string {
	if v.lastNeed == nil {
		return ""
	}
	return ", it waited for " + resourceLabel(v.lastNeed.resource)
}

func describePath(last *visit) string {
	var path []string
	for v := last; v != nil; v = v.lastNeed {
		path = append(path, resourceLabel(v.resource)+" "+seconds(v.ended.Sub(v.started)))
	}
	slices.Reverse(path)
	return strings.Join(path, ", ")
}

func seconds(duration time.Duration) string {
	return fmt.Sprintf("%.1fs", duration.Seconds())
}

func (d *DAG) logPlan() {
	phases, err := d.TopologicalSort()
	if err != nil {
		log.Printf("plan: %v", err)
		return
	}
	for _, phase := range phases {
		var lines []string
		for _, ref := range phase {
			lines = append(lines, resourceLabel(ref)+" needs "+describeNeeds(d.GetNode(ref).Dependencies))
		}
		slices.Sort(lines)
		for _, line := range lines {
			log.Printf("plan: %s", line)
		}
	}
}

func describeNeeds(needs []v1.ResourceRef) string {
	if len(needs) == 0 {
		return "nothing"
	}
	var labels []string
	for _, need := range needs {
		labels = append(labels, resourceLabel(need))
	}
	slices.Sort(labels)
	return strings.Join(labels, ", ")
}
