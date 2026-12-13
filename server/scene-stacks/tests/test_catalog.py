"""合成照片验证持久化、租约恢复、跨设备阶段接续及输入失效，不使用私人图库。"""

from __future__ import annotations

from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from datetime import datetime, timedelta
import json
import hashlib
from pathlib import Path
import shutil
from threading import Event
from uuid import UUID

from PIL import Image
import pytest

from scene_stacks.catalog import Catalog, StaleLeaseError
from scene_stacks.images import ImageCache
from scene_stacks.inference import default_policy, game_policy
from scene_stacks.composition import CompositionResult, Relation, Scale, Shot, load_composition_prompt
from scene_stacks.models import (
    Consistency,
    Decision,
    Framing,
    InventoryEntry,
    Judgement,
    Lease,
    MediaKind,
    PairResult,
    Policy,
    PreparedImage,
    Submission,
)
from pydantic import ValidationError
from scene_stacks.planner import plan
from scene_stacks.source import input_key


def test_cold_input_does_not_block_catalog_http_state(lab: Lab, monkeypatch: pytest.MonkeyPatch) -> None:
    """模拟慢预览读取，验证GPU确认/续约共用的目录锁仍可被独立请求取得。"""
    lab.import_entries((lab.asset(1, seconds=1), lab.asset(2)))
    entered, released = Event(), Event()
    original = lab.catalog.images.prepare

    def cold_prepare(entry: InventoryEntry) -> PreparedImage:
        """entry为合成输入；首个读取等待released，返回真实图像缓存产物。"""
        if not entered.is_set():
            entered.set()
            if not released.wait(5):
                raise RuntimeError("Synthetic image gate timed out")
        return original(entry)

    monkeypatch.setattr(lab.catalog.images, "prepare", cold_prepare)
    with ThreadPoolExecutor(max_workers=2) as executor:
        advancing = executor.submit(lab.catalog.advance)
        try:
            assert entered.wait(2)
            status = executor.submit(lab.catalog.status)
            assert status.result(timeout=1)["phase"] == "full"
        finally:
            released.set()
        advancing.result(timeout=2)


def result(merge: bool) -> PairResult:
    """以merge生成可辨识的合成模型证据；拒绝时显式无反向，不伪造模型输出。"""
    judgment = Judgement(
        decision=Decision.MERGE if merge else Decision.SPLIT,
        subject=Consistency.CONSISTENT if merge else Consistency.DIFFERENT,
        setting=Consistency.CONSISTENT,
        framing=Framing.SIMILAR,
        reason="Same setting" if merge else "Different subject",
    )
    return PairResult(
        forward=judgment,
        reverse=judgment if merge else None,
        forward_raw='{"forward":true}',
        reverse_raw='{"reverse":true}' if merge else None,
        seconds=1.5,
    )


@dataclass
class Lab:
    """仅持有本测试目录与合成输入，SQLite和图像均不链接生产路径。"""

    root: Path
    thumbs: Path
    policy: Policy
    catalog: Catalog

    def asset(
        self, index: int, owner: int = 1000, seconds: int = 0, vector: tuple[float, ...] = (1, 0)
    ) -> InventoryEntry:
        """创建index合成照片；owner为账户编号、seconds为拍摄偏移，vector控制CLIP关系。"""
        path = self.thumbs / f"{index}.jpg"
        Image.new("RGB", (24, 24), (index * 25 % 255, 20, 100)).save(path)
        return InventoryEntry(
            id=UUID(int=index),
            owner_id=UUID(int=owner),
            taken=datetime(2026, 11, 22, 12) + timedelta(seconds=seconds),
            stack_id=None,
            revision="2026-11-22T12:00:00+00:00/metadata/content",
            embedding=json.dumps(vector),
            shutter="1/60",
            aperture=1.8,
            preview=str(path),
        )

    def import_entries(self, entries: tuple[InventoryEntry, ...]) -> None:
        """将entries作为本次完整快照提交，候选仍由真实规划器生成。"""
        self.catalog.refresh_inventory(entries, {str(entry.id): input_key(entry) for entry in entries})

    def reopen(self) -> None:
        """模拟NAS协调器重启，仅关闭并重开本测试目录。"""
        self.catalog.close()
        self.catalog = Catalog(self.root, self.policy, ImageCache(self.root, self.thumbs, self.policy))


@pytest.fixture
def lab(tmp_path: Path) -> Lab:
    """以tmp_path建立独立HDD替身，返回仅含合成数据的目录对象。"""
    thumbs = tmp_path / "thumbnails"
    thumbs.mkdir()
    root, policy = tmp_path / "state", default_policy()
    return Lab(root, thumbs, policy, Catalog(root, policy, ImageCache(root, thumbs, policy)))


class TestScenePlanning:
    """验证时间、账户、EXIF以及完全链接不变量。"""

    def test_long_burst_is_bounded(self, lab: Lab) -> None:
        """连续连拍按时间切段，即使向量完全相同也不生成跨段全排列。"""
        entries = tuple(lab.asset(i, seconds=i) for i in range(1, 24))
        groups = plan(entries, lab.policy)
        assert [len(group.members) for group in groups] == [10, 10, 3]
        assert [e.id for group in groups for e in group.members] == [e.id for e in reversed(entries)]

    def test_no_semantic_chaining(self, lab: Lab) -> None:
        """A像B、B像C而A不像C时，三张不能靠中间照片串成一个CLIP候选。"""
        entries = (
            lab.asset(1, seconds=2, vector=(1, 0)),
            lab.asset(2, seconds=1, vector=(0.8660254, 0.5)),
            lab.asset(3, vector=(0.5, 0.8660254)),
        )
        groups = plan(entries, lab.policy)
        assert [len(group.members) for group in groups] == [2, 1]
        assert {entry.id for entry in groups[0].members} == {UUID(int=1), UUID(int=2)}

    def test_owner_span_and_missing_inputs(self, lab: Lab) -> None:
        """不同账户、超10分钟以及缺CLIP均不能进入同一多张组。"""
        entries = (
            lab.asset(1),
            lab.asset(2, seconds=601),
            lab.asset(3, owner=2000),
            lab.asset(4).model_copy(update={"embedding": None}),
        )
        groups = plan(entries, lab.policy)
        assert len(groups) == 3 and all(len(group.members) == 1 for group in groups)
        assert not entries[-1].ready


class TestGameSceneVariants:
    """验证截图准入、规则隔离、旧断点兼容和NAS接续边界，不接触真实照片。"""

    def test_camera_contract_matches_frozen_validation(self) -> None:
        """固定已完成跨日期实测的提示/Schema/裁剪版本，不让正式接线静默更换镜头合同。"""
        material = json.dumps(
            [
                load_composition_prompt(),
                Shot.model_json_schema(),
                default_policy().key,
                "center-crop-0.05-0.07-0.95-0.90-v1",
                320,
                20261123,
            ],
            sort_keys=True,
        )
        assert (
            hashlib.sha256(material.encode()).hexdigest()
            == "5221638f6e7dfd4d8480c768e0d60ea12818f84742957dd391aa59ef729a38d9"
        )

    def test_legacy_photo_keys_are_unchanged(self, lab: Lab) -> None:
        """固定旧生产版本的合成候选键，新增截图功能不能让照片全量重跑。"""
        entries = (lab.asset(1), lab.asset(2))
        assert default_policy().key == "c35c33bc27ab6935ca1847ac923579c79aea4a8abc081268ff2b98b01e301e50"
        assert (
            plan(entries, lab.policy)[0].key
            == "05f34ad5fa5134194cdb81112256a2fc1ba1a1d741046e9fbb4270d905e81247"
        )
        assert game_policy().key != lab.policy.key

    def test_missing_exif_is_allowed_only_for_trusted_game_kind(self, lab: Lab) -> None:
        """无EXIF照片继续待输入；显式准入的截图不伪造快门和光圈。"""
        photo = lab.asset(1).model_copy(update={"shutter": None, "aperture": None})
        screenshot = photo.model_copy(update={"kind": MediaKind.STEAM})
        assert not photo.ready and screenshot.ready
        assert screenshot.shutter is None and screenshot.aperture is None

    def test_domains_and_games_do_not_mix(self, lab: Lab) -> None:
        """同向量的生活照片及不同游戏仍形成独立候选，不能以相似性跨域串组。"""
        photo = (lab.asset(1), lab.asset(2))
        game_a = lab.asset(3).model_copy(update={"kind": MediaKind.STEAM, "game": "111"})
        game_b = lab.asset(4).model_copy(update={"kind": MediaKind.STEAM, "game": "222"})
        groups = plan((*photo, game_a, game_b), lab.policy)
        assert sorted(len(group.members) for group in groups) == [1, 1, 2]
        assert (
            next(group for group in groups if len(group.members) == 2).key == plan(photo, lab.policy)[0].key
        )

    def test_old_gpu_cannot_claim_game_and_merge_requires_camera(self, lab: Lab) -> None:
        """旧GPU只获得照片；截图不能仅凭原场景结果确认合并，拒绝不会消耗当前租约。"""
        entries = tuple(lab.asset(index).model_copy(update={"kind": MediaKind.STEAM}) for index in (1, 2))
        lab.import_entries(entries)
        lab.catalog.advance()
        assert lab.catalog.claim("gpu", "old-gpu") is None
        lease = lab.catalog.claim("gpu-game", "game-gpu")
        assert lease is not None and lease.policy == game_policy()
        with pytest.raises(ValueError, match="composition"):
            lab.catalog.submit(Submission(key=lease.key, token=lease.token, result=result(True)))
        shot = Shot(
            image_a_subject="Figure",
            image_a_scale=Scale.MEDIUM,
            image_b_subject="Figure",
            image_b_scale=Scale.MEDIUM,
            same_foreground=Relation.YES,
            same_shot_scale=Relation.YES,
            same_viewpoint=Relation.YES,
            reason="Same view",
        )
        camera = CompositionResult(forward=shot, reverse=shot, forward_raw="f", reverse_raw="r", seconds=1)
        accepted = result(True).model_copy(update={"composition": camera})
        lab.catalog.submit(Submission(key=lease.key, token=lease.token, result=accepted))
        lab.catalog.advance()
        lab.catalog.publish()
        published = json.loads((lab.root / "published" / f"{entries[0].owner_id}.json").read_text())
        assert len(published["groups"]) == 1
        lab.reopen()
        assert lab.catalog.status()["pairs"] == {"done": 1}

    def test_game_nas_needs_its_own_backend_validation(self, lab: Lab) -> None:
        """照片NAS已验证也不能领取新镜头规则；独立验证后才允许NAS截图增量。"""
        lab.catalog.validate_nas()
        lab.import_entries(())
        lab.catalog.advance()
        lab.import_entries(
            tuple(lab.asset(index).model_copy(update={"kind": MediaKind.STEAM}) for index in (1, 2))
        )
        lab.catalog.advance()
        assert lab.catalog.phase() == "incremental"
        assert lab.catalog.claim("nas", "nas-before") is None
        lab.catalog.validate_game_nas()
        lease = lab.catalog.claim("nas", "nas-after")
        assert lease is not None and lease.policy == game_policy()

    def test_legacy_ack_is_idempotent_with_new_optional_fields(self, lab: Lab) -> None:
        """旧结果JSON缺少composition字段时，同租约重发仍幂等，不重算或覆盖持久证据。"""
        lab.import_entries((lab.asset(1), lab.asset(2)))
        lab.catalog.advance()
        lease = lab.catalog.claim("gpu", "old-gpu")
        assert lease is not None
        submitted = Submission(key=lease.key, token=lease.token, result=result(True))
        lab.catalog.submit(submitted)
        assert "composition" not in json.loads(
            lab.catalog.db.execute("SELECT result FROM pair WHERE key=?", (lease.key,)).fetchone()[0]
        )
        old_json = result(True).model_dump_json(exclude={"composition"})
        lab.catalog.db.execute("UPDATE pair SET result=? WHERE key=?", (old_json, lease.key))
        lab.catalog.db.commit()
        lab.catalog.submit(submitted)
        assert (
            lab.catalog.db.execute("SELECT result FROM pair WHERE key=?", (lease.key,)).fetchone()[0]
            == old_json
        )


class TestSharedInputBoundary:
    """跨平台输入协议只允许派生图片路径，不能把NAS任务变成Windows任意文件读取。"""

    @pytest.mark.parametrize(
        "name",
        (
            "../worker-token",
            "inputs/aa/../../worker-token",
            "inputs/aa/..\\..\\source-dsn",
            "inputs/C:/Users/private.jpg",
        ),
    )
    def test_rejects_cross_platform_escape(self, name: str) -> None:
        """验证name中的相对跳转、反斜线或盘符在读取文件前被协议边界拒绝。"""
        valid = "inputs/aa/" + "a" * 64 + ".jpg"
        with pytest.raises(ValidationError):
            Lease(
                key="fixture",
                token="fixture",
                images=(name, valid),
                image_shas=("0" * 64, "0" * 64),
                policy=default_policy(),
            )


class TestDurableSceneCatalog:
    """验证已确认结果经重启仍有效，GPU完成后NAS接续且重复ACK不重算。"""

    def test_newest_ready_group_precedes_older_queued_work(self, lab: Lab) -> None:
        """先排旧组再加入新组，验证领取遵循拍摄倒序而非pair插入次序，租约中的组不会重复领取。"""
        older = (lab.asset(1), lab.asset(2, seconds=1))
        lab.import_entries(older)
        lab.catalog.advance()
        old_key = lab.catalog.db.execute("SELECT key FROM pair").fetchone()[0]
        newer = (lab.asset(3, seconds=3600), lab.asset(4, seconds=3601))
        lab.import_entries((*older, *newer))
        lab.catalog.advance()
        first = lab.catalog.claim("gpu", "newest-first")
        assert first is not None and first.key != old_key
        second = lab.catalog.claim("gpu", "older-ready")
        assert second is not None and second.key == old_key
        assert lab.catalog.claim("gpu", "no-duplicate") is None

    def test_restart_ack_and_nas_handoff(self, lab: Lab) -> None:
        """重启后保留已合组的两张；新单张只和后来补传的未定组图片配对。"""
        a, b = lab.asset(1), lab.asset(2, seconds=1)
        lab.import_entries((a, b))
        lab.catalog.validate_nas()
        lab.catalog.advance()
        assert lab.catalog.claim("nas", "nas-test") is None
        lease = lab.catalog.claim("gpu", "gpu-test")
        assert lease is not None
        lab.reopen()
        submission = Submission(key=lease.key, token=lease.token, result=result(True))
        lab.catalog.submit(submission)
        lab.catalog.submit(submission)
        with pytest.raises(StaleLeaseError):
            lab.catalog.submit(Submission(key=lease.key, token=lease.token, result=result(False)))
        lab.catalog.advance()
        assert lab.catalog.status()["phase"] == "incremental"
        lab.catalog.publish()
        manifest = json.loads((lab.root / "published" / (str(a.owner_id) + ".json")).read_text())
        assert len(manifest["groups"]) == 1
        assert {member["id"] for member in manifest["groups"][0]["members"]} == {str(a.id), str(b.id)}
        assert "embedding" not in json.dumps(manifest) and "forward_raw" not in json.dumps(manifest)
        c = lab.asset(3, seconds=-1)
        lab.import_entries((a, b, c))
        lab.catalog.advance()
        assert lab.catalog.claim("gpu", "gpu-test") is None
        assert lab.catalog.claim("nas", "nas-test") is None
        lab.catalog.publish()
        updated = json.loads((lab.root / "published" / (str(a.owner_id) + ".json")).read_text())
        assert updated["groups"] == manifest["groups"]
        d = lab.asset(4, seconds=-601)
        lab.import_entries((a, b, c, d))
        lab.catalog.advance()
        nas = lab.catalog.claim("nas", "nas-test")
        assert nas is not None and nas.key != lease.key
        assert lab.catalog.status()["pairs"] == {"done": 1, "leased": 1}

    def test_lease_expiry_and_stale_submit(self, lab: Lab) -> None:
        """旧工人超过租约并被接替后，其迟到结果不能覆盖新工人。"""
        lab.import_entries((lab.asset(1), lab.asset(2)))
        lab.catalog.advance()
        first = lab.catalog.claim("gpu", "first", now=1000)
        assert first is not None
        second = lab.catalog.claim("gpu", "second", now=1601)
        assert second is not None and first.key == second.key and first.token != second.token
        with pytest.raises(StaleLeaseError):
            lab.catalog.submit(Submission(key=first.key, token=first.token, result=result(False)))
        lab.catalog.submit(Submission(key=second.key, token=second.token, result=result(True)))
        lab.catalog.advance()
        assert lab.catalog.status()["pairs"] == {"done": 1}

    def test_cold_start_renewal_preserves_current_worker(self, lab: Lab) -> None:
        """NAS冷启动较久时通过真实租约续约延长保有期；接替后旧凭据无法再续约。"""
        lab.import_entries((lab.asset(1), lab.asset(2)))
        lab.catalog.advance()
        first = lab.catalog.claim("gpu", "cold-worker", now=1000)
        assert first is not None
        lab.catalog.renew(first, now=1590)
        assert lab.catalog.claim("gpu", "other", now=1601) is None
        second = lab.catalog.claim("gpu", "other", now=2191)
        assert second is not None
        with pytest.raises(StaleLeaseError):
            lab.catalog.renew(first, now=2192)

    def test_bounded_failures_are_not_completion(self, lab: Lab) -> None:
        """同一任务三次失败后保留失败，禁止把全量切到正常增量或发布未经判断的组。"""
        a, b = lab.asset(1), lab.asset(2)
        lab.import_entries((a, b))
        lab.catalog.advance()
        for _ in range(3):
            lease = lab.catalog.claim("gpu", "broken-model")
            assert lease is not None
            lab.catalog.submit(Submission(key=lease.key, token=lease.token, error="Model unavailable"))
        lab.catalog.advance()
        assert lab.catalog.status()["phase"] == "full_needs_attention"
        assert lab.catalog.status()["failed_candidates"] == 1
        lab.catalog.publish()
        manifest = json.loads((lab.root / "published" / (str(a.owner_id) + ".json")).read_text())
        assert manifest["groups"] == []

    def test_content_change_invalidates_and_removal_unpublishes(self, lab: Lab) -> None:
        """改变图片内容时旧组失效，新内容只能与未定组的照片比较；源移出时间线后发布为空，不继续引用旧组。"""
        a, b = lab.asset(1), lab.asset(2)
        lab.import_entries((a, b))
        lab.catalog.advance()
        first = lab.catalog.claim("gpu", "first")
        assert first is not None
        lab.catalog.submit(Submission(key=first.key, token=first.token, result=result(True)))
        lab.catalog.advance()
        lab.catalog.publish()
        Image.new("RGB", (24, 24), "yellow").save(Path(b.preview or ""))
        changed = b.model_copy(update={"revision": "2026-11-22T12:00:01+00:00/metadata/edited"})
        lab.import_entries((a, changed))
        lab.catalog.validate_nas()
        lab.catalog.advance()
        next_lease = lab.catalog.claim("nas", "nas-test")
        assert next_lease is None
        lab.catalog.publish()
        assert not json.loads((lab.root / "published" / (str(a.owner_id) + ".json")).read_text())["groups"]
        lab.import_entries((a, changed, lab.asset(3)))
        lab.catalog.advance()
        edited = lab.catalog.claim("nas", "nas-test")
        assert edited is not None and edited.key != first.key
        lab.import_entries(())
        lab.catalog.publish()
        manifest = json.loads((lab.root / "published" / (str(a.owner_id) + ".json")).read_text())
        assert manifest["groups"] == []

    def test_visual_rejection_stops_group_bridge(self, lab: Lab) -> None:
        """CLIP相近但视觉拒绝的两个主体必须保持单张，即使同一段内还有相似照片。"""
        a, b, c = lab.asset(1, seconds=2), lab.asset(2, seconds=1), lab.asset(3)
        lab.import_entries((a, b, c))
        lab.catalog.advance()
        first = lab.catalog.claim("gpu", "gpu-test")
        assert first is not None
        lab.catalog.submit(Submission(key=first.key, token=first.token, result=result(False)))
        lab.catalog.advance()
        second = lab.catalog.claim("gpu", "gpu-test")
        assert second is not None
        lab.catalog.submit(Submission(key=second.key, token=second.token, result=result(True)))
        lab.catalog.advance()
        lab.catalog.publish()
        manifest = json.loads((lab.root / "published" / (str(a.owner_id) + ".json")).read_text())
        assert len(manifest["groups"]) == 1
        assert [member["id"] for member in manifest["groups"][0]["members"]] == [str(b.id), str(c.id)]

    def test_wal_snapshot_restores_confirmed_results(self, lab: Lab) -> None:
        """在线备份包含尚在WAL中的确认结果，恢复后直接发布分组，不重新调用模型。"""
        a, b = lab.asset(1), lab.asset(2)
        lab.import_entries((a, b))
        lab.catalog.advance()
        lease = lab.catalog.claim("gpu", "gpu-test")
        assert lease is not None
        lab.catalog.submit(Submission(key=lease.key, token=lease.token, result=result(True)))
        lab.catalog.advance()
        snapshot = lab.root / "snapshot.sqlite"
        lab.catalog.backup(snapshot)
        recovered_root = lab.root.parent / "recovered"
        recovered_root.mkdir()
        shutil.copyfile(snapshot, recovered_root / "catalog.sqlite")
        recovered = Catalog(recovered_root, lab.policy, ImageCache(recovered_root, lab.thumbs, lab.policy))
        try:
            assert recovered.status()["pairs"] == {"done": 1}
            recovered.publish()
            manifest = json.loads((recovered_root / "published" / (str(a.owner_id) + ".json")).read_text())
            assert len(manifest["groups"]) == 1
        finally:
            recovered.close()

    def test_pending_preview_can_join_without_source_key_change(self, lab: Lab) -> None:
        """预览文件后补齐且数据库版本键未变化时，可用性变化仍能写入并由NAS接续。"""
        a, b = lab.asset(1), lab.asset(2)
        pending = b.model_copy(update={"available": False, "source_key": "unchanged-probe-key"})
        lab.import_entries((a, pending))
        lab.catalog.advance()
        assert lab.catalog.status()["pending_inputs"] == 1
        lab.catalog.validate_nas()
        ready = pending.model_copy(update={"available": True})
        lab.import_entries((a, ready))
        assert lab.catalog.entry(str(b.id)).available
        lab.catalog.advance()
        assert lab.catalog.claim("nas", "nas-test") is not None

    @pytest.mark.parametrize("merge", [True, False])
    def test_old_revoked_reviews_survive_backfill(self, lab: Lab, merge: bool) -> None:
        """模拟旧版重划候选后升级。历史合组和明确拆分的单张都不再进入补传任务。"""
        a, b = lab.asset(1), lab.asset(2, seconds=1)
        lab.import_entries((a, b))
        lab.catalog.validate_nas()
        lab.catalog.advance()
        lease = lab.catalog.claim("gpu", "review")
        assert lease is not None
        lab.catalog.submit(Submission(key=lease.key, token=lease.token, result=result(merge)))
        lab.catalog.advance()
        lab.catalog.publish()
        path = lab.root / "published" / (str(a.owner_id) + ".json")
        before = json.loads(path.read_text())["groups"]
        c = lab.asset(3, seconds=2)
        entries = (a, b, c)
        lab.catalog.replace_inventory(
            entries, plan(entries, lab.policy), {str(e.id): input_key(e) for e in entries}
        )
        lab.catalog.advance()
        lab.reopen()
        lab.catalog.restore_reviews()
        lab.catalog.advance()
        assert lab.catalog.claim("nas", "after-recovery") is None
        assert lab.catalog.status()["pairs"] == {"done": 1}
        edited = a.model_copy(update={"revision": "2026-11-22T13:00:00+00:00/rating/content"})
        lab.import_entries((edited, b, c, lab.asset(4, seconds=603)))
        lab.catalog.advance()
        assert lab.catalog.claim("nas", "outside-window") is None
        lab.catalog.publish()
        after = json.loads(path.read_text())["groups"]
        assert [g["id"] for g in after] == [g["id"] for g in before]
        assert len(after) == int(merge)
        lab.reopen()
        lab.catalog.restore_reviews()
        lab.import_entries((edited, b, c, lab.asset(5, seconds=-598)))
        lab.catalog.advance()
        assert lab.catalog.claim("nas", "exact-boundary") is not None
        row = lab.catalog.db.execute("SELECT members FROM candidate WHERE active=1 AND done=0").fetchone()
        assert set(json.loads(row[0])) == {str(c.id), str(UUID(int=5))}

    def test_closed_prefix_is_not_reopened(self, lab: Lab) -> None:
        """未完成候选中已拒绝的首张不能再与补传照片配对，剩余租约重启后继续有效。"""
        entries = tuple(lab.asset(i, seconds=-i) for i in range(1, 4))
        lab.import_entries(())
        lab.catalog.advance()
        lab.catalog.validate_nas()
        lab.import_entries(entries)
        lab.catalog.advance()
        lease = lab.catalog.claim("nas", "initial")
        assert lease is not None
        lab.catalog.submit(Submission(key=lease.key, token=lease.token, result=result(False)))
        lab.catalog.advance()
        pending = lab.catalog.claim("nas", "second")
        assert pending is not None
        lab.import_entries((*entries, lab.asset(4)))
        lab.catalog.advance()
        assert lab.catalog.claim("nas", "extra") is None
        lab.catalog.submit(Submission(key=pending.key, token=pending.token, result=result(True)))
        lab.catalog.advance()
        assert lab.catalog.status()["pairs"] == {"done": 2}

    def test_sparse_snapshot_preserves_coverage_and_reviews(
        self, lab: Lab, monkeypatch: pytest.MonkeyPatch
    ) -> None:
        """部分载荷配合全量探针，不反序列化未变化的已定组成员，移除和待输入统计仍准确。"""
        a, b, c = lab.asset(1), lab.asset(2), lab.asset(3, seconds=5000)
        pending = c.model_copy(update={"available": False})
        lab.import_entries((a, b, pending))
        lab.catalog.advance()
        lease = lab.catalog.claim("gpu", "first")
        assert lease
        lab.catalog.submit(Submission(key=lease.key, token=lease.token, result=result(True)))
        lab.catalog.advance()
        lab.catalog.restore_reviews()
        lab.catalog.validate_nas()
        original = lab.catalog.entry
        loaded: set[str] = set()

        def track(asset_id: str) -> InventoryEntry:
            """记录本次刷新读取的向量来源，返回原目录条目。"""
            loaded.add(asset_id)
            return original(asset_id)

        monkeypatch.setattr(lab.catalog, "entry", track)
        d = lab.asset(4, seconds=5001)
        keys = {**lab.catalog.source_keys(), str(d.id): input_key(d)}
        with pytest.raises(ValueError, match="does not cover"):
            lab.catalog.refresh_inventory((), keys)
        lab.catalog.refresh_inventory((d,), keys)
        assert lab.catalog.status()["inventory"] == 4
        assert lab.catalog.status()["pending_inputs"] == 1
        assert not loaded
        keys[str(c.id)] = input_key(c)
        lab.catalog.refresh_inventory((c,), keys)
        assert lab.catalog.status()["pending_inputs"] == 0
        assert loaded.isdisjoint({str(a.id), str(b.id)})
        lab.catalog.advance()
        assert lab.catalog.claim("nas", "backfill") is not None
        del keys[str(b.id)]
        lab.catalog.refresh_inventory((), keys)
        assert lab.catalog.status()["inventory"] == 3
        assert lab.catalog.source_keys() == keys
        lab.catalog.publish()
        assert not json.loads((lab.root / "published" / (str(a.owner_id) + ".json")).read_text())["groups"]
