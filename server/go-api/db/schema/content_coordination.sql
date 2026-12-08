-- 封存行始终存在，未知存量资产的提交与同步上传通过同一代数行排序。
INSERT INTO public.fork_content_catalog("fingerprintVersion") VALUES(1) ON CONFLICT DO NOTHING;

-- 延迟到事务末尾，允许新上传先插入 asset、再在同一事务创建版本；元数据更新不使指纹失效。
CREATE FUNCTION public.fork_content_inventory_generation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP='UPDATE' THEN
    IF (OLD."originalPath",OLD.checksum,OLD."contentChecksum",OLD."backupChecksum",OLD."backupMetadata",OLD."backupSourceId",OLD."libraryId",OLD."isOffline")
       IS NOT DISTINCT FROM
       (NEW."originalPath",NEW.checksum,NEW."contentChecksum",NEW."backupChecksum",NEW."backupMetadata",NEW."backupSourceId",NEW."libraryId",NEW."isOffline") THEN
      RETURN NULL;
    END IF;
  END IF;
  IF EXISTS(SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId"
    WHERE v."assetId"=NEW.id AND v.current AND o.state='ready' AND o."fingerprintVersion"=1) THEN
    RETURN NULL;
  END IF;
  UPDATE public.fork_content_index SET status='changed' WHERE "assetId"=NEW.id;
  UPDATE public.fork_content_catalog SET generation=generation+1 WHERE "fingerprintVersion"=1;
  RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER fork_content_inventory_generation
AFTER INSERT OR UPDATE ON public.asset DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION public.fork_content_inventory_generation();
