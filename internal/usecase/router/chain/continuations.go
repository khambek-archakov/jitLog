package chain

// continuations groups every active-draft handoff — training's and
// schedule's (both the create-draft and the edit-draft kind), profile's
// own edit-draft, competition's (create-draft, edit-draft and the admin's
// merge-draft), and catalog's own city-filter draft — behind one Handler.
// These do NOT split by domain the way training/schedule/competition's own
// sub-packages do: each one claims whatever belongs to its dialog once its
// own draft exists, so they all have to run ahead of every trigger. Input
// that doesn't belong to it — /start, or some other screen's button —
// drops the draft and moves on (see abandons), so an unfinished dialog
// never blocks the rest of the bot. The order here is fixed and must not
// change:
// training's draft, training's edit-draft, schedule's draft, schedule's
// edit-draft, profile's edit-draft, competition's draft, competition's
// edit-draft, competition's merge-draft, catalog's city-draft.
func continuations(d Dependencies) Handler {
	return sequence{
		&draftContinuation{create: d.TrainingCreate, drafts: d.TrainingDraft},
		&editDraftContinuation{update: d.TrainingUpdate, edits: d.TrainingEditDraft},
		&scheduleDraftContinuation{create: d.ScheduleCreate, drafts: d.ScheduleDraft},
		&scheduleEditDraftContinuation{update: d.ScheduleUpdate, edits: d.ScheduleEditDraft},
		&profileEditDraftContinuation{profile: d.Profile, edits: d.ProfileEditDraft},
		&competitionDraftContinuation{create: d.CompetitionCreate, drafts: d.CompetitionDraft},
		&competitionEditDraftContinuation{update: d.CompetitionUpdate, edits: d.CompetitionEditDraft},
		&competitionMergeDraftContinuation{moderate: d.CompetitionModerate, drafts: d.CompetitionMergeDraft},
		&catalogCityDraftContinuation{list: d.CatalogList, drafts: d.CatalogCityDraft},
	}
}
