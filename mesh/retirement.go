package mesh

import (
	"errors"
	"fmt"
	"maps"
)

const retirementsFile = "etcd-retirements.json"

// Keep cleanup independent of voter delivery. Retain the enrollment until both
// the retirement marker and stop have been acknowledged by this participant.
type retirement struct {
	ID     string `json:"member_id"`
	Node   string `json:"node"`
	Peer   string `json:"peer"`
	Pubkey string `json:"pubkey"`
}

func (c *Controller) retirementFor(name, id string) retirement {
	d := c.enrolled[name]
	return retirement{ID: id, Node: d.Node, Peer: c.member(name).PeerURL, Pubkey: d.Pubkey}
}

func (c *Controller) setRetirement(name string, task *retirement) error {
	next := make(map[string]retirement, len(c.retiring)+1)
	maps.Copy(next, c.retiring)
	if task == nil {
		delete(next, name)
	} else {
		next[name] = *task
	}
	if err := c.save(retirementsFile, next); err != nil {
		return err
	}
	c.retiring = next
	return nil
}

func (c *Controller) checkRetirement(name string) error {
	if _, ok := c.retiring[name]; ok {
		return fmt.Errorf("дождитесь остановки выведенного участника etcd %s", name)
	}
	return nil
}

func (c *Controller) retireMember(name string, members []EtcdMember) error {
	task := c.retiring[name]
	if task != c.retirementFor(name, task.ID) || task.Node == "" || len(members) == 0 {
		return errors.New("не удалось подтвердить выведенного участника")
	}
	for _, m := range members {
		if m.Name == name || m.ID == task.ID || contains(m.PeerURLs, task.Peer) {
			return errors.New("участник снова в составе etcd")
		}
	}
	if err := c.stopRetiredMember(name); err != nil {
		return err
	}
	return c.setRetirement(name, nil)
}

func (c *Controller) retryRetirement(name string, members []EtcdMember, j *Job) {
	if err := c.retireMember(name, members); err != nil {
		msg := fmt.Sprintf("Остановка etcd на %s отложена: %v", name, err)
		c.step(j, msg)
		c.eventLevel(msg, "error")
		return
	}
	c.step(j, "etcd остановлен; данные сохранены на ноде")
}
