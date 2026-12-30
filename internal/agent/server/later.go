package server

import (
	"sync"
	"time"
)

// maxDelay: work is not put off for ever while new reasons for it keep coming in.
const maxDelay = 10 * time.Second

// laterWork runs something once, a moment after the last request for it. A key takes memory only until then.
type laterWork struct {
	mu   sync.Mutex
	jobs map[string]*laterJob
	busy sync.WaitGroup
}

type laterJob struct {
	timer *time.Timer
	since time.Time
	work  func()
	begun bool
}

var later laterWork

func (l *laterWork) do(key string, delay time.Duration, work func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if job := l.jobs[key]; job != nil {
		// Else the old one goes ahead, and what it can't cover yet gets a job of its own.
		if time.Since(job.since) < maxDelay && job.timer.Stop() {
			job.work = work
			job.timer.Reset(delay)
			return
		}
	}
	if l.jobs == nil {
		l.jobs = map[string]*laterJob{}
	}
	job := &laterJob{since: time.Now(), work: work}
	l.busy.Add(1) // from now on, so that flush also waits for one that another has replaced here
	job.timer = time.AfterFunc(delay, func() { l.run(key, job) })
	l.jobs[key] = job
}

func (l *laterWork) run(key string, job *laterJob) {
	l.mu.Lock()
	if l.jobs[key] == job {
		delete(l.jobs, key)
	}
	if job.begun {
		l.mu.Unlock()
		return
	}
	job.begun = true
	l.mu.Unlock()
	defer l.busy.Done()
	job.work()
}

// flush does everything that is still waiting now and waits for what has begun, because this process ends.
func (l *laterWork) flush() {
	for {
		l.mu.Lock()
		var key string
		var job *laterJob
		for key, job = range l.jobs {
			break
		}
		l.mu.Unlock()
		if job == nil {
			l.busy.Wait()
			return
		}
		job.timer.Stop()
		l.run(key, job)
	}
}
