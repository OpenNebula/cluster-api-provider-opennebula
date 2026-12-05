/*
Copyright 2026, OpenNebula Project, OpenNebula Systems.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package cloud

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	goca "github.com/OpenNebula/one/src/oca/go/src/goca"
)

var (
	methodNameRe = regexp.MustCompile(`<methodName>([^<]+)</methodName>`)
	vmIDRe       = regexp.MustCompile(`<(?:i4|int)>(\d+)</(?:i4|int)>`)
)

type fakeONE struct {
	vms     map[int]string // VM ID to name
	noIP    map[int]bool   // VMs whose CONTEXT has no ETH0_IP
	poolErr string         // one.vmpool.info fails with this message
	infoErr string         // one.vm.info fails with this message
}

func (f fakeONE) clients(t *testing.T) *Clients {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		method := methodNameRe.FindStringSubmatch(string(body))
		if method == nil {
			t.Errorf("no methodName in request: %s", body)
			return
		}
		switch method[1] {
		case "one.vmpool.info":
			if f.poolErr != "" {
				writeRPC(w, false, f.poolErr)
				return
			}
			var pool strings.Builder
			pool.WriteString("<VM_POOL>")
			for id, name := range f.vms {
				pool.WriteString(f.vmXML(id, name))
			}
			pool.WriteString("</VM_POOL>")
			writeRPC(w, true, pool.String())
		case "one.vm.info":
			if f.infoErr != "" {
				writeRPC(w, false, f.infoErr)
				return
			}
			id := vmIDRe.FindStringSubmatch(string(body))
			if id == nil {
				t.Errorf("no VM ID in one.vm.info request: %s", body)
				return
			}
			vmID, _ := strconv.Atoi(id[1])
			writeRPC(w, true, f.vmXML(vmID, f.vms[vmID]))
		default:
			t.Errorf("unexpected XML-RPC method %q", method[1])
		}
	}))
	t.Cleanup(srv.Close)
	return &Clients{RPC2: goca.NewDefaultClient(goca.NewConfig("user", "pass", srv.URL))}
}

func (f fakeONE) vmXML(id int, name string) string {
	context := fmt.Sprintf("<ETH0_IP>10.0.0.%d</ETH0_IP>", id)
	if f.noIP[id] {
		context = "<NETWORK>NO</NETWORK>"
	}
	return fmt.Sprintf("<VM><ID>%d</ID><NAME>%s</NAME><TEMPLATE><CONTEXT>%s</CONTEXT></TEMPLATE></VM>",
		id, name, context)
}

func writeRPC(w http.ResponseWriter, ok bool, body string) {
	status := 0
	if ok {
		status = 1
	}
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(body)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><methodResponse><params><param><value><array><data>`+
		`<value><boolean>%d</boolean></value><value><string>%s</string></value>`+
		`<value><i4>0</i4></value></data></array></value></param></params></methodResponse>`,
		status, esc)
}

func TestMachineLookup(t *testing.T) {
	tests := []struct {
		name         string
		fake         fakeONE
		wantID       int  // ID after LookupByName
		wantNotFound bool // LookupByName and ByName return ErrMachineNotFound
		lookupErr    bool
		byNameErr    bool
	}{
		{name: "found", fake: fakeONE{vms: map[int]string{3: "other", 7: "m1"}}, wantID: 7},
		{name: "not found", fake: fakeONE{vms: map[int]string{3: "other"}},
			wantID: -1, wantNotFound: true, lookupErr: true, byNameErr: true},
		{name: "pool error", fake: fakeONE{poolErr: "[one.vmpool.info] boom"},
			wantID: -1, lookupErr: true, byNameErr: true},
		{name: "duplicate name", fake: fakeONE{vms: map[int]string{3: "m1", 7: "m1"}},
			wantID: -1, lookupErr: true, byNameErr: true},
		{name: "vm info error", fake: fakeONE{vms: map[int]string{7: "m1"}, infoErr: "[one.vm.info] boom"},
			wantID: 7, byNameErr: true},
		{name: "no ETH0_IP", fake: fakeONE{vms: map[int]string{7: "m1"}, noIP: map[int]bool{7: true}},
			wantID: 7, byNameErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clients := tt.fake.clients(t)

			m, _ := NewMachine(clients, WithMachineName("m1"))
			err := m.LookupByName("m1")
			if (err != nil) != tt.lookupErr {
				t.Fatalf("LookupByName() error = %v, want error %v", err, tt.lookupErr)
			}
			if got := errors.Is(err, ErrMachineNotFound); got != tt.wantNotFound {
				t.Errorf("LookupByName() not found = %v, want %v (err: %v)", got, tt.wantNotFound, err)
			}
			if m.ID != tt.wantID {
				t.Errorf("LookupByName() ID = %d, want %d", m.ID, tt.wantID)
			}

			m, _ = NewMachine(clients, WithMachineName("m1"))
			err = m.ByName("m1")
			if (err != nil) != tt.byNameErr {
				t.Fatalf("ByName() error = %v, want error %v", err, tt.byNameErr)
			}
			if got := errors.Is(err, ErrMachineNotFound); got != tt.wantNotFound {
				t.Errorf("ByName() not found = %v, want %v (err: %v)", got, tt.wantNotFound, err)
			}
			if !tt.byNameErr && m.Address4 != fmt.Sprintf("10.0.0.%d", tt.wantID) {
				t.Errorf("ByName() Address4 = %q", m.Address4)
			}
		})
	}
}
