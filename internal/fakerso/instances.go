// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// instanceExtras is what hangs on an instance besides its size: disks,
// firewall and backup schedules; and the metric alert rules.
type instanceExtras struct {
	// Disks are the additional disks. Every instance also has a root disk,
	// which is listed but not kept here.
	Disks []*Disk
	// DiskTasks are the queued changes of disks, oldest first. A task is done
	// the second time the tasks are listed.
	DiskTasks []*DiskTask
	// DiskTaskError makes the disk changes queued from now on fail with it.
	DiskTaskError string
	// ForgetTasks answers for no task, as the platform does when its record is
	// gone; LoseInstances accepts an instance and never makes it.
	ForgetTasks, LoseInstances bool
	// OtherHost holds the instances that run on another host than the rest.
	OtherHost map[int64]bool
	// Firewalls holds an instance's firewall once it was changed.
	Firewalls map[int64]*Firewall
	// FirewallConflicts is how many of the next changes of a rule are
	// refused because "somebody else" changed the list.
	FirewallConflicts int
	// BackupSchedules and AlertRules map id to the object.
	BackupSchedules map[string]map[string]any
	// BackupSchedulesOff answers like a platform without them.
	BackupSchedulesOff bool
	AlertRules         map[string]map[string]any
	nextExtra          int
}

// Disk is an additional disk of an instance.
type Disk struct {
	Name, Device string
	VMID         int64
	SizeGiB      int64
}

// DiskTask is a queued change of a disk.
type DiskTask struct {
	ID, Type, Status, Error string
	VMID                    int64
	looks                   int
	apply                   func()
}

// Firewall is an instance's firewall. Rules hold what the API returns, but
// for the position.
type Firewall struct {
	Enabled             bool
	PolicyIn, PolicyOut string
	Rules               []map[string]any
	version             int
}

func newInstanceExtras() instanceExtras {
	return instanceExtras{OtherHost: map[int64]bool{}, Firewalls: map[int64]*Firewall{},
		BackupSchedules: map[string]map[string]any{}, AlertRules: map[string]map[string]any{}}
}

// Change runs a function while the server answers nothing, for a test that
// changes something behind the provider's back.
func (s *Server) Change(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// Asked is how often an operation was called.
func (s *Server) Asked(op string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, request := range s.Requests {
		if request == op {
			n++
		}
	}
	return n
}

func (s *Server) nextID() string {
	s.nextExtra++
	return fmt.Sprintf("00000000-0000-4000-a000-%012d", s.nextExtra)
}

// diskItems lists the disks the way volumes does.
func (s *Server) diskItems() []map[string]any {
	item := func(vmid, gib int64, name, device string, root bool) map[string]any {
		return map[string]any{
			"id": fmt.Sprintf("vm/%d/%s", vmid, device), "kind": "INSTANCE_DISK", "name": name, "vmid": vmid, "device": device, "root": root,
			"sizeGb": math.Round(float64(gib)*(1<<30)/1e6) / 1e3, "sizeKnown": true, "attached": !strings.HasPrefix(device, "unused"),
			"status": "running", "usedBy": []string{}, "deletable": false,
		}
	}
	items := []map[string]any{}
	for id := range s.VMs {
		items = append(items, item(id, 20, fmt.Sprintf("vm-%d-disk-0", id), "scsi0", true))
	}
	for _, d := range s.Disks {
		if _, there := s.VMs[d.VMID]; there {
			items = append(items, item(d.VMID, d.SizeGiB, d.Name, d.Device, false))
		}
	}
	return items
}

func (s *Server) diskAt(vmid int64, device string) *Disk {
	for _, d := range s.Disks {
		if d.VMID == vmid && d.Device == device {
			return d
		}
	}
	return nil
}

// freeSlot is the first device name of an instance that no disk has.
func (s *Server) freeSlot(vmid int64, prefix string, first int) string {
	for i := first; ; i++ {
		if device := prefix + strconv.Itoa(i); s.diskAt(vmid, device) == nil {
			return device
		}
	}
}

func (s *Server) freeDiskName(vmid int64) string {
	for i := 1; ; i++ {
		name := fmt.Sprintf("vm-%d-disk-%d", vmid, i)
		if !slices.ContainsFunc(s.Disks, func(d *Disk) bool { return d.Name == name }) {
			return name
		}
	}
}

// changeDisk queues a change of a disk.
func (s *Server) changeDisk(w http.ResponseWriter, op, kind string, vmid int64, apply func()) {
	s.DiskTasks = append(s.DiskTasks, &DiskTask{ID: s.nextID(), Type: kind, Status: "QUEUED", Error: s.DiskTaskError, VMID: vmid, apply: apply})
	data(w, map[string]any{op: true})
}

// handleDisks answers the operations on instance disks.
func (s *Server) handleDisks(w http.ResponseWriter, has func(string) bool, input map[string]any) bool {
	vmid, device := number(input["vmid"]), strOf(input, "device")
	_, there := s.VMs[vmid]
	unknown := func() bool {
		if !there {
			gqlError(w, "NOT_FOUND", fmt.Sprintf("VM %d not found", vmid))
		}
		return !there
	}
	switch {
	case has("tenantTasks"):
		tasks := []map[string]any{}
		for _, t := range s.DiskTasks {
			if t.looks++; t.looks == 1 {
				t.Status = "RUNNING"
			} else if t.apply != nil {
				t.Status = "COMPLETED"
				if t.Error != "" {
					t.Status = "FAILED"
				} else {
					t.apply()
				}
				t.apply = nil
			}
			task := map[string]any{"taskId": t.ID, "type": t.Type, "status": t.Status, "progress": 0, "resourceId": strconv.FormatInt(t.VMID, 10), "error": nil}
			if t.Status == "FAILED" {
				task["error"] = t.Error
			}
			tasks = append(tasks, task)
		}
		data(w, map[string]any{"tenantTasks": tasks})
	case has("attachInstanceVolume"):
		size := number(input["sizeGb"])
		if unknown() {
			return true
		}
		if size < 1 || size > 2048 {
			fieldError(w, "sizeGb", "The size must be a whole number of GiB from 1 to 2048")
			return true
		}
		s.changeDisk(w, "attachInstanceVolume", "instance_volume", vmid, func() {
			s.Disks = append(s.Disks, &Disk{Name: s.freeDiskName(vmid), Device: s.freeSlot(vmid, "scsi", 1), VMID: vmid, SizeGiB: size})
		})
	case has("detachInstanceVolume"), has("deleteInstanceVolume"), has("moveInstanceVolume"):
		op := s.Requests[len(s.Requests)-1]
		if unknown() {
			return true
		}
		disk := s.diskAt(vmid, device)
		if disk == nil {
			gqlError(w, "NOT_FOUND", fmt.Sprintf("The instance %d has no disk %s", vmid, device))
			return true
		}
		attached := !strings.HasPrefix(device, "unused")
		if attached != (op == "detachInstanceVolume") {
			gqlError(w, "INSTANCE_DISK_ATTACHED", "The disk is attached. Detach it first")
			return true
		}
		target := number(input["targetVmid"])
		if op == "moveInstanceVolume" && s.OtherHost[vmid] != s.OtherHost[target] {
			gqlError(w, "INSTANCE_NOT_ON_SAME_NODE", "The two instances do not run on the same host")
			return true
		}
		s.changeDisk(w, op, "instance_volume", vmid, func() {
			switch op {
			case "detachInstanceVolume":
				disk.Device = s.freeSlot(vmid, "unused", 0)
			case "deleteInstanceVolume":
				s.Disks = slices.DeleteFunc(s.Disks, func(d *Disk) bool { return d == disk })
			default:
				if target != vmid {
					disk.Name = s.freeDiskName(target)
				}
				disk.VMID, disk.Device = target, s.freeSlot(target, "scsi", 1)
			}
		})
	case has("resizeInstanceDisk"):
		disk := s.diskAt(vmid, strOf(input, "disk"))
		if disk == nil { // the root disk, whose size nothing here depends on
			data(w, map[string]any{"resizeInstanceDisk": true})
			return true
		}
		size := number(input["size"])
		if size <= disk.SizeGiB {
			fieldError(w, "size", "Disks can only grow")
			return true
		}
		s.changeDisk(w, "resizeInstanceDisk", "instance_disk_resize", vmid, func() { disk.SizeGiB = size })
	default:
		return false
	}
	return true
}

func (f *Firewall) digest() any {
	if len(f.Rules) == 0 {
		return nil
	}
	return "rules-" + strconv.Itoa(f.version)
}

func (f *Firewall) out(vmid int64) map[string]any {
	rules := []map[string]any{}
	for i, rule := range f.Rules {
		out := maps.Clone(rule)
		out["pos"] = i
		rules = append(rules, out)
	}
	return map[string]any{"vmid": vmid, "enabled": f.Enabled, "policyIn": f.PolicyIn, "policyOut": f.PolicyOut,
		"optionsDigest": "options", "rules": rules, "rulesDigest": f.digest(), "siteFirewallEnabled": true}
}

// NewFirewall is the firewall of an instance nobody changed.
func NewFirewall() *Firewall { return &Firewall{PolicyIn: "DROP", PolicyOut: "ACCEPT"} }

// Rule is a firewall rule as the API returns it, with the given fields.
func Rule(fields map[string]any) map[string]any {
	rule := map[string]any{"editable": true, "enabled": true, "direction": "IN", "action": "ACCEPT",
		"protocol": nil, "source": nil, "dest": nil, "dport": nil, "sport": nil, "comment": nil, "description": nil}
	maps.Copy(rule, fields)
	return rule
}

// handleFirewall answers the operations on an instance's firewall.
func (s *Server) handleFirewall(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	rule := has("addInstanceFirewallRule") || has("updateInstanceFirewallRule") || has("deleteInstanceFirewallRule") || has("moveInstanceFirewallRule")
	if !rule && !has("instanceFirewall") && !has("setInstanceFirewallOptions") {
		return false
	}
	op, vmid := s.Requests[len(s.Requests)-1], number(v["vmid"])
	if _, there := s.VMs[vmid]; !there {
		gqlError(w, "NOT_FOUND", fmt.Sprintf("VM %d not found", vmid))
		return true
	}
	f := s.Firewalls[vmid]
	if f == nil {
		f = NewFirewall()
		s.Firewalls[vmid] = f
	}
	given, _ := v["rule"].(map[string]any)
	pos := int(number(v["pos"]))
	if rule && s.FirewallConflicts > 0 {
		s.FirewallConflicts--
		f.version++
		gqlError(w, "CONFLICT", "The rules were changed meanwhile")
		return true
	}
	if op != "addInstanceFirewallRule" && rule {
		if v["digest"] != f.digest() {
			gqlError(w, "CONFLICT", "The rules were changed meanwhile")
			return true
		}
		if pos >= len(f.Rules) || f.Rules[pos]["editable"] == false {
			gqlError(w, "NOT_FOUND", "There is no such rule")
			return true
		}
	}
	switch op {
	case "instanceFirewall":
		data(w, map[string]any{"instanceFirewall": f.out(vmid)})
		return true
	case "setInstanceFirewallOptions":
		if on, ok := input["enabled"].(bool); ok {
			f.Enabled = on
		}
		if policy := strOf(input, "policyIn"); policy != "" {
			f.PolicyIn = policy
		}
		if policy := strOf(input, "policyOut"); policy != "" {
			f.PolicyOut = policy
		}
	case "addInstanceFirewallRule":
		added := Rule(given)
		if len(f.Rules) == 0 || fmt.Sprint(f.Rules[0]) != fmt.Sprint(added) {
			f.Rules = slices.Insert(f.Rules, 0, added)
		}
	case "updateInstanceFirewallRule":
		f.Rules[pos] = Rule(given)
	case "deleteInstanceFirewallRule":
		f.Rules = slices.Delete(f.Rules, pos, pos+1)
	case "moveInstanceFirewallRule":
		moved := f.Rules[pos]
		f.Rules = slices.Insert(slices.Delete(f.Rules, pos, pos+1), int(number(v["to"])), moved)
	}
	f.version++
	data(w, map[string]any{"changed": f.out(vmid)})
	return true
}

// handleBackupsAndAlerts answers the operations on backup schedules and
// metric alert rules.
func (s *Server) handleBackupsAndAlerts(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	vmid := number(v["vmid"])
	if input != nil {
		vmid = number(input["vmid"])
	}
	id := strOf(v, "id")
	switch {
	case has("instanceBackupSchedules"), has("createInstanceBackupSchedule"), has("updateInstanceBackupSchedule"), has("deleteInstanceBackupSchedule"):
		op := s.Requests[len(s.Requests)-1]
		if _, there := s.VMs[vmid]; !there {
			gqlError(w, "NOT_FOUND", fmt.Sprintf("VM %d not found", vmid))
			return true
		}
		if s.BackupSchedulesOff && op != "instanceBackupSchedules" {
			gqlError(w, "NOT_CONFIGURED", "Backup schedules are not offered here")
			return true
		}
		if op == "updateInstanceBackupSchedule" {
			id = strOf(input, "id")
		}
		held, there := s.BackupSchedules[id]
		if !there && (op == "updateInstanceBackupSchedule" || op == "deleteInstanceBackupSchedule") {
			gqlError(w, "NOT_FOUND", "No such backup schedule")
			return true
		}
		switch op {
		case "instanceBackupSchedules":
			items, limit := []map[string]any{}, 10
			for _, key := range sortedKeys(s.BackupSchedules) {
				if number(s.BackupSchedules[key]["vmid"]) == vmid {
					items = append(items, s.BackupSchedules[key])
				}
			}
			if s.BackupSchedulesOff {
				items, limit = nil, 0
			}
			data(w, map[string]any{op: map[string]any{"items": items, "limit": limit}})
		case "deleteInstanceBackupSchedule":
			delete(s.BackupSchedules, id)
			data(w, map[string]any{op: true})
		default:
			if held == nil {
				id = s.nextID()
				held = map[string]any{"id": id, "createdBy": "test", "createdAt": "2026-01-01T00:00:00Z"}
				s.BackupSchedules[id] = held
			}
			for _, key := range []string{"vmid", "name", "keepLast", "enabled"} {
				held[key] = input[key]
			}
			held["schedule"] = strings.Join(strings.Fields(strOf(input, "schedule")), " ")
			data(w, map[string]any{op: held})
		}
	case has("createMetricAlertRule"):
		id = s.nextID()
		rule := maps.Clone(input)
		rule["id"], rule["state"], rule["unit"] = id, "UNKNOWN", "PERCENT"
		s.AlertRules[id] = rule
		data(w, map[string]any{"createMetricAlertRule": rule})
	case has("metricAlertRule"), has("updateMetricAlertRule"), has("deleteMetricAlertRule"):
		op := s.Requests[len(s.Requests)-1]
		rule, there := s.AlertRules[id]
		if !there {
			gqlError(w, "NOT_FOUND", "No such alert rule")
			return true
		}
		switch op {
		case "updateMetricAlertRule":
			maps.Copy(rule, input)
			data(w, map[string]any{op: rule})
		case "deleteMetricAlertRule":
			delete(s.AlertRules, id)
			data(w, map[string]any{op: true})
		default:
			data(w, map[string]any{op: rule})
		}
	default:
		return false
	}
	return true
}
