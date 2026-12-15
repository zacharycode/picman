// This module is appended only to an isolated copy of v0.1.97's lib.rs.
#[cfg(test)]
mod mygo_roundtrip {
    use super::*;
    fn fixture() -> PathBuf {
        PathBuf::from(std::env::var_os("PICMAN_ROUNDTRIP").unwrap())
    }
    #[test]
    fn original_writes() {
        let root = fixture();
        fs::create_dir(root.join("Icons")).unwrap();
        for name in ["Icons/keep.png", "Icons/restore.png", "Icons/trash.png"] {
            image::RgbaImage::from_pixel(400, 200, image::Rgba([245, 38, 54, 255]))
                .save(root.join(name))
                .unwrap();
            write_folder_asset_metadata(
                normalize_path(&root),
                name.to_string(),
                FolderAssetMetadata {
                    favorite: true,
                    note: "原版备注".to_string(),
                    tags: vec!["原版".to_string()],
                    ..Default::default()
                },
            )
            .unwrap();
        }
        move_to_trash(normalize_path(&root), vec!["Icons/restore.png".to_string()]).unwrap();
        let assets = scan_library_folder(normalize_path(&root)).unwrap().assets;
        let a = assets.iter().find(|a| a.name == "keep.png").unwrap();
        generate_thumbnail_result(
            &root,
            &ThumbnailSource {
                id: a.id.clone(),
                kind: a.kind.clone(),
                relative_path: a.relative_path.clone(),
                source_path: a.source_path.clone(),
            },
            "standard",
        )
        .unwrap();
        let fresh = scan_library_folder(normalize_path(&root)).unwrap().assets;
        library_catalog::write_catalog_assets(&root, &fresh).unwrap();
    }
    #[test]
    fn original_reads() {
        let root = fixture();
        let saved = library_catalog::read_catalog_assets(&root);
        assert_eq!(saved.len(), 2);
        assert!(saved.iter().all(|a| a.thumbnail_ready));
        let fresh = scan_library_folder(normalize_path(&root)).unwrap().assets;
        for a in fresh {
            assert!(a.thumbnail_ready, "missing cache for {}", a.name);
            assert!(saved.iter().any(|r| r.id == a.id));
            assert!(a.favorite);
            if a.name == "restore.png" {
                assert_eq!(a.note, "Go 修改");
                assert!(a.tags.contains(&"原版".to_string()));
            }
        }
        let bin = read_trash_manifest(&root).unwrap().items;
        assert_eq!(bin.len(), 1);
        assert_eq!(bin[0].name, "trash.png");
        let restored = restore_from_trash(normalize_path(&root), vec![bin[0].id.clone()]).unwrap();
        assert_eq!(restored[0].note, "原版备注");
        assert!(root.join("Icons/trash.png").is_file());
    }
}
