package skillmgr

import (
	"errors"
	"strings"
)

// Run dispatches a parsed public Skill command. Map keys use the CLI catalog's
// argument destinations. Repeated options retain their original order.
func Run(words []string, args map[string][]string) (any, int) {
	o := options(args)
	verb := strings.Join(words, " ")
	if verb == "skills explain" {
		return explain(o)
	}
	s, err := loadSource(o, verb != "skills recover")
	if err != nil {
		return errDoc(2, err)
	}
	if verb == "skills recover" {
		return recovery(s, o)
	}
	if err = s.validateModel(); err != nil {
		return errDoc(2, err)
	}
	if verb == "skills audit" {
		return s.audit()
	}
	if s.cfg.Version != 3 {
		return errDoc(2, errors.New("Client evidence requires a v3 client model"))
	}
	switch verb {
	case "skills clients detect":
		return document{"version": 3, "consumers": s.detect()}, 0
	case "skills clients capture", "skills clients capture-binding", "skills clients verify", "skills doctor":
		return clientCommand(s, words[len(words)-1], o)
	}
	return errDoc(2, errors.New("Use Skillshare directly for distribution"))
}
