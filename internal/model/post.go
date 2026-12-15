package model

import "time"

type Reaction struct {
	Emoji string `yaml:"emoji"`
	Count int    `yaml:"count"`
}

type Media struct {
	FileID int64  `yaml:"file_id"`
	Type   string `yaml:"type"`
	File   string `yaml:"file"`
	MIME   string `yaml:"mime,omitempty"`
	Size   int64  `yaml:"size,omitempty"`
}

type Post struct {
	ID        int        `yaml:"id"`
	AlbumIDs  []int      `yaml:"album_ids,omitempty"`
	Date      time.Time  `yaml:"date"`
	Source    string     `yaml:"source"`
	Views     int        `yaml:"views,omitempty"`
	Forwards  int        `yaml:"forwards,omitempty"`
	Reactions []Reaction `yaml:"reactions,omitempty"`
	Media     []Media    `yaml:"media,omitempty"`
	Deleted   bool       `yaml:"deleted,omitempty"`
	EditedAt  *time.Time `yaml:"edited_at,omitempty"`
	Body      string     `yaml:"-"`
}
