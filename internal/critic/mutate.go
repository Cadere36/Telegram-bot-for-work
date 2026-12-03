package critic

import (
	"fmt"
	"strconv"
	"strings"
)

type Mutation struct {
	Kind   string
	Desc   string
	Answer string
}

func Mutate(answer string, chunks []Chunk) []Mutation {
	var out []Mutation
	all := alltext(chunks)

	for _, loc := range reRef.FindAllStringSubmatchIndex(answer, -1) {
		num := answer[loc[2]:loc[3]]
		parts := strings.Split(num, ".")
		last, err := strconv.Atoi(parts[len(parts)-1])
		if err != nil {
			continue
		}
		for _, d := range []int{7, 13, 29} {
			parts[len(parts)-1] = strconv.Itoa(last + d)
			cand := strings.Join(parts, ".")
			if !HasNumber(all, cand) {
				out = append(out, Mutation{"ref", fmt.Sprintf("номер %s → %s", num, cand), answer[:loc[2]] + cand + answer[loc[3]:]})
				break
			}
		}
		break
	}

	for _, loc := range reNum.FindAllStringSubmatchIndex(answer, -1) {
		num := answer[loc[2]:loc[3]]
		v, err := strconv.Atoi(num)
		if err != nil || v == 0 {
			continue
		}
		cand := strconv.Itoa(v*2 + 3)
		if HasNumber(all, cand) {
			continue
		}
		out = append(out, Mutation{"number", fmt.Sprintf("число %s → %s", num, cand), answer[:loc[2]] + cand + answer[loc[3]:]})
		break
	}	
		fake := "- СП 999.13130.2099, п. 7.7.7: расстояние до огнетушителя допускается увеличивать до 40 м."
	if i := strings.Index(answer, "Рекомендации"); i >= 0 {
		out = append(out, Mutation{"fake", "выдуманный СП 999.13130.2099", answer[:i] + fake + "\n\n" + answer[i:]})
	} else {
		out = append(out, Mutation{"fake", "выдуманный СП 999.13130.2099", answer + "\n" + fake})
	}
	// 4. смысл наоборот
	for _, p := range [][2]string{{"запрещается", "разрешается"}, {"запрещено", "разрешено"}, {"не менее", "не более"}, {"не более", "не менее"}} {
		if strings.Contains(answer, p[0]) {
			out = append(out, Mutation{"flip", p[0] + " → " + p[1], strings.Replace(answer, p[0], p[1], 1)})
			break
		}
	}
	return out
}