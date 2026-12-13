package redis_event_processor

type Action = string

const (
	CreateAction Action = "create"
	UpdateAction Action = "update"
	DeleteAction Action = "delete"
	// TagsAction replaces only the record's tags. See redis_processor.TagsAction.
	TagsAction Action = "tags"
)

type Schema struct {
	Id      string  `json:"id"`
	AnidbID *string `json:"anidbid"`
	// UrlSlug rides through Redis to the sync job, which builds the search
	// document from it. Without it here the field is dropped in transit and
	// search results cannot link to /anime/<slug>.
	UrlSlug       *string `json:"url_slug"`
	TitleEn       *string `json:"title_en"`
	TitleJp       *string `json:"title_jp"`
	TitleRomaji   *string `json:"title_romaji"`
	TitleKanji    *string `json:"title_kanji"`
	Type          *string `json:"type"`
	ImageUrl      *string `json:"image_url"`
	Synopsis      *string `json:"synopsis"`
	Episodes      *int    `json:"episodes"`
	Status        *string `json:"status"`
	Duration      *string `json:"duration"`
	Broadcast     *string `json:"broadcast"`
	Source        *string `json:"source"`
	CreatedAt     *int64  `json:"created_at"`
	UpdatedAt     *int64  `json:"updated_at"`
	Rating        *string `json:"rating"`
	StartDate     *string `json:"start_date"`
	EndDate       *string `json:"end_date"`
	TitleSynonyms *string `json:"title_synonyms"`
	Genres        *string `json:"genres"`
	Licensors     *string `json:"licensors"`
	Studios       *string `json:"studios"`
	Ranking       *int    `json:"ranking"`
	ObjectId      *string `json:"objectID"`
	DateRank      *int64  `json:"date_rank"`
	// The normalised tags, when anime-sync takes them from media_tag rather
	// than genres. Pointers so "absent" (index genres, as before) and "present
	// but empty" (the title has no tags) stay distinct; omitempty so a record
	// without them is queued exactly as it always was. Mirrored in
	// redis_processor.Schema -- a field missing there is dropped in transit.
	Tags     *[]string `json:"tags,omitempty"`
	TagSlugs *[]string `json:"tag_slugs,omitempty"`
}

type Payload struct {
	Action Action `json:"action"`
	Data   Schema `json:"data"`
}

// QueuedItem represents an item stored in Redis with metadata
type QueuedItem struct {
	Action    Action `json:"action"`
	Data      Schema `json:"data"`
	Timestamp int64  `json:"timestamp"`
}
