package uiapp

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const searchDebounce = 30 * time.Millisecond

// View constructs the exact 2-row shell of original Picman v0.1.97:
// Row 1: 38px global top bar (traffic lights + Inspector toggle + Settings)
// Row 2: Sidebar (218px) | Center Assets Pane (ViewToolbar + TagBar + GPU Grid + StatusBar, the multi-select pill floating above) | Inspector (202px)

func (a *AppState) View() {
	a.ctx = ui.Current()
	a.ApplyTheme()
	a.startBridge()
	extDone := make(chan struct{})
	a.extDone = extDone
	go func() {
		defer close(extDone)
		_, _ = a.ensureExtension()
	}()

	a.lightbox.InitAnimations()
	a.bindWorkspace()
	a.bindTextIndex()
	a.bindRecorder()

	// Trim GPU texture & Lightbox caches when window is hidden to save RAM & battery
	ui.Effect(func() {
		if a.ctx.WindowHidden().Get() {
			a.texCache.TrimTo(64 * 1024 * 1024)
			if !a.lightbox.IsOpen() {
				a.lightbox.ClearCache()
			}
			a.FlushPrefs()
		}
	})

	a.followFolderViews()

	// Reactive filter recomputation whenever any filter or sort signal changes
	ui.WatchFunc(func() bool {
		_ = a.navSection.Get()
		_ = a.activeFolder.Get()
		_ = a.activeTag.Get()
		_ = a.activeKind.Get()
		_ = a.thumbFilter.Get()
		_ = a.minRating.Get()
		_ = a.colorIndex.Get()
		_ = a.colorMinShare.Get()
		_ = a.customColorHex.Get()
		_ = a.sortField.Get()
		_ = a.sortDesc.Get()
		return true
	}, func(_, _ bool) { a.RecomputeFilter() }, nil)

	// Search is debounced so a burst of keystrokes (or an IME commit) filters once.
	ui.WatchFunc(func() string { return a.searchQuery.Get() }, func(_, q string) {
		if a.searchCancel != nil {
			a.searchCancel()
			a.searchCancel = nil
		}
		if q == "" {
			a.RecomputeFilter()
			return
		}
		a.searchCancel = a.ctx.After(searchDebounce, func() {
			a.searchCancel = nil
			a.RecomputeFilter()
		})
	}, nil)

	// Global keyboard shortcuts (guarding text inputs via FocusTakesText)
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.paletteOpen.Peek() {
			a.CloseCommandPalette()
			return
		}
		if a.activeModal.Peek() != ModalNone {
			a.closeDialog()
			return
		}
		if a.filterOpen.Peek() || a.sortOpen.Peek() || a.libraryMenuOpen.Peek() {
			a.filterOpen.Set(false)
			a.sortOpen.Set(false)
			a.libraryMenuOpen.Set(false)
			return
		}
		if a.lightbox.IsOpen() {
			a.lightbox.Close()
			return
		}
		if a.navSection.Peek() == NavTrash {
			clear(a.trashSelected)
			a.trashRev.Update(func(v uint64) uint64 { return v + 1 })
			return
		}
		a.ClearSelection()
	})

	// ⌘K opens/closes the Sooty-style Command Palette (folders, tags, libraries, actions + pinyin!)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if a.activeModal.Peek() != ModalNone {
			return
		}
		if a.lightbox.IsOpen() {
			a.lightbox.Close()
		}
		if a.paletteOpen.Peek() {
			a.CloseCommandPalette()
		} else {
			a.OpenCommandPalette()
		}
	})

	// ⌘F focuses the unified topbar search input immediately
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if a.activeModal.Peek() != ModalNone || a.lightbox.IsOpen() {
			return
		}
		if a.navSection.Peek() == NavTrash {
			a.navSection.Set(NavLibrary)
		}
		a.searchInputEl.Focus()
	})

	ui.Shortcut(0, ui.KeySpace, func() {
		if a.ctx.FocusTakesText() || a.activeModal.Peek() != ModalNone || a.navSection.Peek() == NavTrash {
			return
		}
		if a.lightbox.IsOpen() {
			if a.lightbox.ToggleVideoPlay() {
				return
			}
			if a.lightbox.slideshow.Peek() {
				a.lightbox.ToggleSlidePause()
				return
			}
			a.lightbox.Close()
			return
		}
		vp := a.primaryVis.Peek()
		if vp < 0 && len(a.visibleIdx) > 0 {
			a.SelectSingle(0)
			vp = 0
		}
		if vp >= 0 {
			if rect, ok := a.gallery.TileWindowRect(vp); ok {
				a.lightbox.Open(vp, rect)
			}
		}
	})

	// P plays or stops a slideshow (from the gallery or the lightbox).
	ui.Shortcut(0, ui.KeyP, func() {
		if a.ctx.FocusTakesText() || a.activeModal.Peek() != ModalNone || a.navSection.Peek() == NavTrash {
			return
		}
		a.lightbox.ToggleSlideshow()
	})

	// Ratings: 0–5 in the gallery, ⌥0–⌥5 anywhere (0 and 1 zoom in the lightbox).
	for n, key := range []ui.Key{ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5} {
		rating := n
		ui.Shortcut(ui.Alt, key, func() {
			if a.ctx.FocusTakesText() || a.activeModal.Peek() != ModalNone || a.navSection.Peek() == NavTrash {
				return
			}
			a.SetRatingSelected(rating)
		})
		if key == ui.Key0 || key == ui.Key1 {
			continue // registered below together with the lightbox zoom keys
		}
		ui.Shortcut(0, key, func() {
			if a.ctx.FocusTakesText() || a.activeModal.Peek() != ModalNone || a.navSection.Peek() == NavTrash || a.lightbox.IsOpen() {
				return
			}
			a.SetRatingSelected(rating)
		})
	}

	ui.Shortcut(0, ui.KeyEnter, func() {
		if (a.activeModal.Peek() == ModalCollect || a.activeModal.Peek() == ModalMove) && !a.ctx.FocusTakesText() {
			a.confirmDestination()
			return
		}
		if a.ctx.FocusTakesText() || a.activeModal.Peek() != ModalNone || a.lightbox.IsOpen() || a.navSection.Peek() == NavTrash {
			return
		}
		vp := a.primaryVis.Peek()
		if vp < 0 && len(a.visibleIdx) > 0 {
			a.SelectSingle(0)
			vp = 0
		}
		if vp >= 0 {
			if rect, ok := a.gallery.TileWindowRect(vp); ok {
				a.lightbox.Open(vp, rect)
			}
		}
	})

	for _, k := range []ui.Key{ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown} {
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			ui.Shortcut(mods, k, func() {
				vertical := k == ui.KeyUp || k == ui.KeyDown
				delta := 1
				if k == ui.KeyUp || k == ui.KeyLeft {
					delta = -1
				}
				if a.paletteOpen.Peek() && vertical && mods == 0 {
					a.stepPaletteSelection(delta)
					return
				}
				if a.ctx.FocusTakesText() || a.navSection.Peek() == NavTrash {
					return
				}
				if (a.activeModal.Peek() == ModalCollect || a.activeModal.Peek() == ModalMove) && vertical {
					a.stepFolder(delta)
					return
				}
				if a.activeModal.Peek() != ModalNone {
					return
				}
				if a.lightbox.IsOpen() {
					if !vertical {
						a.lightbox.Step(delta)
					}
					return
				}
				if vertical == (a.axis.Peek() == "上下键") {
					a.gallery.StepSelection(delta, 0, mods == ui.Shift)
				}
			})
		}
	}
	for _, k := range []ui.Key{ui.KeyUp, ui.KeyDown} {
		ui.Shortcut(ui.Cmd, k, func() {
			if a.ctx.FocusTakesText() || a.activeModal.Peek() != ModalNone || a.navSection.Peek() == NavTrash || a.lightbox.IsOpen() || len(a.visibleIdx) == 0 {
				return
			}
			pos := 0
			if k == ui.KeyDown {
				pos = len(a.visibleIdx) - 1
			}
			a.SelectSingle(pos)
			a.gallery.ScrollToTile(pos)
		})
	}
	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		a.FlushPrefs()
		if a.window != nil {
			a.window.Hide()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
		if a.activeModal.Peek() == ModalNone {
			a.CommitNotePrimary()
		}
	})

	ui.Shortcut(ui.Cmd, ui.KeyA, func() {
		if !a.ctx.FocusTakesText() && a.activeModal.Peek() == ModalNone && !a.lightbox.IsOpen() {
			if a.navSection.Peek() == NavTrash {
				for _, it := range a.trashItems {
					a.trashSelected[it.ID] = true
				}
				a.trashRev.Update(func(v uint64) uint64 { return v + 1 })
				return
			}
			a.SelectAllVisible()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyC, func() {
		if !a.ctx.FocusTakesText() && a.activeModal.Peek() == ModalNone {
			if a.navSection.Peek() != NavTrash {
				a.CopyPrimaryToClipboard()
			}
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyV, func() {
		if !a.ctx.FocusTakesText() && a.activeModal.Peek() == ModalNone {
			a.PasteFromClipboard()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyO, func() {
		a.PickAndOpenLibrary()
	})

	ui.Shortcut(ui.Cmd, ui.KeyEqual, func() {
		if a.lightbox.IsOpen() {
			a.lightbox.ZoomBy(1.25)
		} else {
			a.AdjustThumbSize(10)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyMinus, func() {
		if a.lightbox.IsOpen() {
			a.lightbox.ZoomBy(0.8)
		} else {
			a.AdjustThumbSize(-10)
		}
	})
	for _, key := range []ui.Key{ui.Key0, ui.Key1, ui.KeyMinus, ui.KeyEqual, ui.KeyF, ui.KeyB} {
		k := key
		ui.Shortcut(0, k, func() {
			if a.activeModal.Peek() != ModalNone || a.ctx.FocusTakesText() {
				return
			}
			if !a.lightbox.IsOpen() {
				// In the gallery 0 clears and 1 sets one star.
				if (k == ui.Key0 || k == ui.Key1) && a.navSection.Peek() != NavTrash {
					a.SetRatingSelected(map[ui.Key]int{ui.Key0: 0, ui.Key1: 1}[k])
				}
				return
			}
			switch k {
			case ui.Key0:
				a.lightbox.ResetZoom()
			case ui.Key1:
				a.lightbox.ToggleActualSize()
			case ui.KeyMinus:
				a.lightbox.ZoomBy(.8)
			case ui.KeyEqual:
				a.lightbox.ZoomBy(1.25)
			case ui.KeyF:
				a.ToggleFavoriteSelected()
			case ui.KeyB:
				a.lightbox.CycleBackdrop()
			}
		})
	}
	// ⌘\ toggles the full-height Sooty-style sidebar; ⌘I toggles Inspector (works in Lightbox too!); ⌘, opens Settings
	ui.Shortcut(ui.Cmd, ui.KeyBackslash, func() {
		if a.activeModal.Peek() == ModalNone && !a.lightbox.IsOpen() {
			a.ToggleSidebar()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyI, func() {
		if a.ctx.FocusTakesText() || a.activeModal.Peek() != ModalNone {
			return
		}
		if a.lightbox.IsOpen() {
			a.lightbox.ToggleInspector()
		} else {
			a.ToggleInspector()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		if a.lightbox.IsOpen() {
			return
		}
		if a.activeModal.Peek() == ModalSettings {
			a.activeModal.Set(ModalNone)
		} else {
			a.OpenSettings()
		}
	})

	ui.Shortcut(ui.Cmd, ui.Key0, func() {
		if a.lightbox.IsOpen() {
			a.lightbox.ResetZoom()
		} else if a.activeModal.Peek() == ModalNone {
			a.tileSize.Set(150)
			a.ScheduleSavePrefs()
		}
	})

	fill := s.Of(s.Width(s.Fill), s.Height(s.Fill))

	ui.ZStack().OnDataDrop(transfer.DropOptions{Formats: collectFormats}, func(drop transfer.Drop) { a.acceptData(drop.Data) }).OnFileDrop(a.OpenCollectForFiles).Style(fill, s.Background(s.Palette.Background)).Children(func() {
		// Static token values (including all painter icons) must be read again
		// when the user changes appearance or macOS switches day/night mode.
		ui.DynamicOn(func() bool { return a.ctx.Theme().Dark }, func(_ bool) {
			// Full-height macOS / Sooty split layout:
			// Left: Full-height Sidebar (traffic lights sit cleanly at top of sidebar!)
			// Right: 44px Unified Main Toolbar + (Center Gallery + Footer Density Bar | Inspector)
			ui.Row().Style(fill, s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
				ui.Show(a.sidebarOpen, func() {
					a.renderSidebar()
					a.resizer("调整左侧栏宽度", a.sidebarWidth, false, false)
				})

				ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
					a.renderUnifiedTopBar()

					ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
						// Center Workspace
						ui.ZStack().Style(s.Grow(1), s.Height(s.Fill), s.Background(func() s.Color { return a.tokens().Bg }), s.Overflow(s.Clip)).Children(func() {
							ui.Show(func() bool { return a.navSection.Get() != NavTrash }, func() {
								ui.Column().Style(fill).Children(func() {
									a.renderActiveFilterBar()
									a.renderDuplicatesBar()
									a.renderStorageViewBar()
									a.gallery.Render()
									a.renderStatusBar()
								})
								a.renderMultiSelectBar()
							})

							ui.Show(func() bool { return a.navSection.Get() == NavTrash }, func() {
								a.renderTrashView()
							})
						})

						ui.Show(func() bool { return a.navSection.Get() != NavTrash }, func() { a.renderInspector() })
					})
				})
			})

			// Floating window-level popovers (Sort, Filter, Library Switcher)
			a.renderSortAndFilterPopovers()
			a.renderLibrarySwitcherPopover()
		})
		// Hero Shared-Element Lightbox overlay
		a.lightbox.Render()

		// Right-slide Settings Drawer & Dialog Modals
		a.renderModals()

		// ⌘K Sooty Command Palette overlay
		a.renderCommandPalette()

		// Toast notifications
		ui.ToastViewport(func(v ui.Element) {
			v.Style(s.Position(s.Absolute), s.Bottom(32), s.Left(300))
		})
	})
}
