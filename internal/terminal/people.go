package terminal

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

func (l *link) people(req, info fields) fields {
	op := text(req["operator"])
	if l.busy {
		switch op {
		case "EditPerson", "EditPersonsNew", "DelPerson", "DeletePersons", "DeleteAllPerson":
			return failure(req, l.id, 410, "EditPersonsNew is busy")
		}
	}
	switch op {
	case "EditPersonsNew", "DeletePersons":
		return l.startBatch(req, info)
	case "QueryProgress":
		if l.busy {
			return reply(req, l.id, fields{"QueryType": "EditPersonsNew", "Status": "3"})
		}
		return reply(req, l.id, fields{"QueryType": "None", "Status": "0"})
	case "DeleteAllPerson":
		if number(info["deleteall"], 0) != 1 {
			return failure(req, l.id, 463, "Parameter deleteall error")
		}
		if err := l.db.ClearPersons(l.id); err != nil {
			return failure(req, l.id, 465, "database error")
		}
		l.restart = true
		return reply(req, l.id, nil)
	case "QueryPerson":
		keys, err := l.db.PersonIDs(l.id)
		if err != nil {
			return failure(req, l.id, 465, "database error")
		}
		n := strconv.Itoa(len(keys))
		return reply(req, l.id, fields{"totalPersonNum": n, "queryPersonNum": n, "customId": strings.Join(keys, ",")})
	case "SearchPersonList":
		return l.listPeople(req, info)
	}

	id := text(info["customId"])
	if id == "" {
		if op == "SearchPerson" {
			return failure(req, l.id, 463, "Parameter customId error")
		}
		return failure(req, l.id, 461, "can't find customId")
	}
	p, err := l.db.GetPerson(l.id, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return failure(req, l.id, 465, "database error")
	}
	if op == "EditPerson" {
		person, code := l.edit(info, p, false)
		if code != 200 {
			return failure(req, l.id, code, "person update failed")
		}
		return reply(req, l.id, fields{"personId": text(person.PersonID), "customId": id})
	}
	if err != nil {
		out := failure(req, l.id, 464, "not people!")
		info := out["info"].(fields)
		info["personId"] = "0"
		info["customId"] = id
		return out
	}
	if op == "DelPerson" {
		if err = l.db.DeletePersons(l.id, []string{id}); err != nil {
			return failure(req, l.id, 465, "database error")
		}
		return reply(req, l.id, fields{"personId": text(p.PersonID), "customId": id})
	}
	out := reply(req, l.id, personFields(p, false))
	if number(info["Picture"], 0) == 1 && p.Blob != "" {
		out["pic"], err = l.db.ReadPhoto(p.Blob)
		if err != nil {
			return failure(req, l.id, 465, "photo unavailable")
		}
	}
	return out
}

func (l *link) edit(in fields, p store.Person, batch bool) (store.Person, int) {
	id := text(in["customId"])
	if id == "" || len(id) > 48 {
		return p, 461
	}
	p.Pic, p.PicURI = text(in["pic"]), text(in["picURI"])
	if batch && p.Pic != "" {
		return p, 481
	}
	if p.CustomID == "" && p.Pic == "" && p.PicURI == "" {
		if batch {
			return p, 481
		}
		return p, 471
	}
	p.CustomID, p.Source = id, "mqtt"
	if _, ok := in["name"]; ok {
		p.Name = text(in["name"])
	}
	if p.Name == "" {
		p.Name = id
	}
	if _, ok := in["personType"]; ok {
		p.Type = number(in["personType"], -1)
	}
	if p.Type != 0 && p.Type != 1 {
		return p, 462
	}
	if p.Info == nil {
		p.Info = fields{}
	}
	for key, v := range in {
		switch key {
		case "pic", "picURI", "customId", "name", "personType", "PersonalPassword":
		case "cardValidBegin":
			p.Start = text(v)
		case "cardValidEnd":
			p.End = text(v)
		default:
			p.Info[key] = v
		}
	}
	if number(in["tempCardType"], -1) == 0 {
		p.Start = ""
		p.End = ""
	}
	saved, err := l.db.UpsertPerson(l.id, p)
	if err == nil {
		return saved, 200
	}
	switch {
	case batch && p.PicURI != "":
		return p, 465
	case batch:
		return p, 469
	case p.PicURI != "":
		return p, 472
	case p.Pic != "":
		return p, 463
	default:
		return p, 465
	}
}

func personFields(p store.Person, list bool) fields {
	out := fields{"customId": p.CustomID, "name": p.Name}
	for _, key := range []string{"idCard", "telnum1", "birthday", "address"} {
		out[key] = text(p.Info[key])
	}
	if list {
		out["LibID"] = p.PersonID
		out["gender"] = number(p.Info["gender"], 0)
		out["personType"] = p.Type
	} else {
		out["personId"] = text(p.PersonID)
		out["creatTime"] = p.UpdatedAt.Local().Format(deviceTime)
		out["gender"] = text(number(p.Info["gender"], 0))
		out["personType"] = text(p.Type)
	}
	return out
}

func (l *link) listPeople(req, info fields) fields {
	start := max(0, number(info["BeginNO"], 0))
	count := min(2000, max(1, number(info["RequestCount"], 1000)))
	q := text(info["name"])
	dates := []string{"", ""}
	for i, k := range []string{"BeginTime", "EndTime"} {
		if text(info[k]) != "" {
			t, err := localTime(info[k])
			if err != nil {
				return failure(req, l.id, 462, "Parameter error")
			}
			dates[i] = t.Format(deviceTime)
		}
	}
	pt, g := number(info["personType"], 2), number(info["gender"], 2)
	card := text(info["cardNum2"])
	filter := pt != 2 || g != 2 || card != ""
	list := make([]fields, 0)
	offset, limit, total := start, count, 0
	if filter {
		offset, limit = 0, 256
	}
	// Apply optional filters before pagination even when the store only
	// indexes names and timestamps. Memory stays bounded by one page.
	for {
		rows, n, err := l.db.SearchPersons(l.id, q, dates[0], dates[1], offset, limit)
		if err != nil {
			return failure(req, l.id, 462, "Parameter error")
		}
		for _, p := range rows {
			if pt != 2 && p.Type != pt || g != 2 && number(p.Info["gender"], 0) != g || card != "" && card != text(p.Info["cardNum2"]) {
				continue
			}
			if (!filter || total >= start) && len(list) < count {
				list = append(list, personFields(p, true))
			}
			total++
		}
		if !filter {
			total = n
			break
		}
		offset += len(rows)
		if len(rows) == 0 || offset >= n || l.ctx.Err() != nil {
			break
		}
	}
	if total == 0 {
		return failure(req, l.id, 466, "can not find person")
	}
	return fields{"operator": "SearchPersonList-Ack", "code": 200, "messageId": req["messageId"], "info": fields{"facesluiceId": l.id, "TotalPersonNum": total, "PersonNum": len(list), "List": list}}
}

func (l *link) startBatch(req, info fields) fields {
	del := req["operator"] == "DeletePersons"
	rows, ok := req["info"].([]any)
	limit := 1000
	if del {
		rows, ok = info["customId"].([]any)
		limit = 200
	}
	n := number(req["PersonNum"], -1)
	switch {
	case req["DataBegin"] != "BeginFlag":
		return failure(req, l.id, 412, "can not find DataBegin")
	case req["DataEnd"] != "EndFlag":
		return failure(req, l.id, 413, "can not find DataEnd")
	case !ok:
		return failure(req, l.id, 418, "missing batch data")
	case n < 0:
		return failure(req, l.id, 415, "can not find PersonNum")
	case n < 1 || n > limit:
		return failure(req, l.id, 416, "PersonNum out of range")
	case n != len(rows):
		return failure(req, l.id, 417, "PersonNum mismatch")
	}
	if del {
		return l.deleteBatch(req, rows)
	}
	l.busy = true
	l.batch.Go(func() {
		good, bad := []fields{}, []fields{}
		for _, row := range rows {
			if l.ctx.Err() != nil {
				return
			}
			item, _ := row.(fields)
			id := text(item["customId"])
			p, err := l.db.GetPerson(l.id, id)
			code := 469
			if err == nil || errors.Is(err, sql.ErrNoRows) {
				_, code = l.edit(item, p, true)
			}
			if code == 200 {
				good = append(good, fields{"customId": id})
			} else {
				bad = append(bad, fields{"customId": id, "errcode": text(code)})
			}
		}
		l.batchDone <- reply(req, l.id, fields{"AddSucNum": text(len(good)), "AddErrNum": text(len(bad)), "AddSucInfo": good, "AddErrInfo": bad})
	})
	return nil
}

func (l *link) deleteBatch(req fields, rows []any) fields {
	ids := []string{}
	good, bad := []fields{}, []fields{}
	seen := make(map[string]bool)
	for _, v := range rows {
		id := text(v)
		_, err := l.db.GetPerson(l.id, id)
		if err != nil || seen[id] {
			bad = append(bad, fields{"customId": id})
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		good = append(good, fields{"customId": id})
	}
	if len(ids) > 0 {
		if err := l.db.DeletePersons(l.id, ids); err != nil {
			return failure(req, l.id, 465, "database error")
		}
	}
	return reply(req, l.id, fields{"DelSucNum": text(len(good)), "DelErrNum": text(len(bad)), "DelSucInfo": good, "DelErrInfo": bad})
}
