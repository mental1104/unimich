package application

import (
	"context"
	"errors"

	"github.com/mental1104/immich/server/internal/domain"
)

// 固定的 CLIP 文本参考和负例，次序与 exploreScores 对齐；不把图库内容送到文本编码器。
var explorePrompts = []string{
	"a photograph of a city skyline lit up at night",
	"a portrait photograph of a person posing for the camera",
	"a landscape photograph of mountains and green hills",
	"a photograph of snow covered mountain peaks",
	"a photograph of a lake, river or ocean coastline",
	"a close-up photograph of flowers or plants",
	"a wildlife photograph of an animal or a bird",
	"a photograph of architecture, buildings or historic monuments",
	"a photograph of food and dishes on a dining table",
	"a screenshot of a computer or phone screen with text",
	"a screenshot from a video game or cartoon",
	"a photograph of everyday objects indoors",
	"a landscape photograph of clouds in the sky",
	"a group portrait of people smiling",
	"a full length travel portrait of a person",
	"a photograph of a cat or a dog",
	"a photograph of a bird in the wild",
	"a landscape photo of a waterfall, stream or the sea",
	"a photograph of city streets at night with neon lights",
	"a photograph of a historic temple or palace",
	"a photograph of a flower garden or trees",
}

func (s *SmartSearch) ExploreVectors(ctx context.Context) (string, []string, error) {
	config, err := s.info.Configuration(ctx, "admin", false)
	if err != nil {
		return "", nil, err
	}
	enabled, _ := configValue(config, "machineLearning", "enabled").(bool)
	clip, _ := configValue(config, "machineLearning", "clip", "enabled").(bool)
	model, _ := configValue(config, "machineLearning", "clip", "modelName").(string)
	if !enabled || !clip || model == "" || s.embeddings == nil {
		return "", nil, nil
	}
	if err = s.configureModels(config); err != nil {
		return "", nil, err
	}
	language := "en"
	vectors := make([]string, 0, len(explorePrompts))
	for _, prompt := range explorePrompts {
		vector, err := s.embeddings.EncodeText(ctx, domain.TextEncodingRequest{ModelName: model, Query: prompt, Language: &language})
		if err != nil {
			return model, nil, err
		}
		if vector == "" {
			return model, nil, errors.New("empty explore vector")
		}
		vectors = append(vectors, vector)
	}
	return model, vectors, nil
}
