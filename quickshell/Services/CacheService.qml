pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog

// The offline cache of server libraries: its status, the offline rules and the cached tracks.
Singleton {
    id: root

    // cache.status: {limit, used, count, queued, downloading, full, pinned, pinnedOverLimit,
    // libraries: [{library, used, count, excluded}], rules}; a rule: {library ("" = all servers), kind, id,
    // limit, key, local (a local playlist), tracks, cached, size}
    property var cache: ({
            "libraries": [],
            "rules": []
        })
    // "library|key" of rules removed but held back by an Undo toast
    property var hiddenRules: ({})
    // cache.status is read again on a change only while a view shows it (CacheWatch)
    property int _cacheWatchers: 0
    property bool _cacheStale: false

    function watchCache(on) {
        _cacheWatchers += on ? 1 : -1;
        if (_cacheWatchers > 0 && _cacheStale)
            _refreshCache();
    }

    function _onCacheEvent() {
        if (_cacheWatchers > 0)
            _refreshCache();
        else
            _cacheStale = true;
    }

    // every offline rule, server and local, without those held back
    function cacheRules() {
        return (cache.rules ?? []).filter(r => !hiddenRules[(r.library ?? "") + "|" + r.key]);
    }

    // the rules that apply to one server library: scoped to it, or to all servers
    function rulesFor(libraryId) {
        return cacheRules().filter(r => !r.local && (r.library === libraryId || (r.library ?? "") === ""));
    }

    // a server library's status entry {library, used, count, excluded}, or {}
    function cacheLibrary(libraryId) {
        return (cache.libraries ?? []).find(c => c.library === libraryId) ?? {};
    }

    // the capability a server needs to list a rule kind's tracks; "" when any server can
    function ruleCapability(kind) {
        switch (kind) {
        case "everything":
        case "album":
        case "artist":
            return "browse";
        case "playlist":
            return "playlists";
        case "favorites":
            return "favorites";
        }
        return "";
    }

    // scope: a server library, "" for all servers (or, with kind playlist, a local playlist);
    // limit: {songs} or {bytes}, for played and mostPlayed
    function addCacheRule(scope, kind, id, limit) {
        const params = {
            "library": scope,
            "kind": kind
        };
        if (id)
            params.id = id;
        if (limit)
            params.limit = limit;
        const key = scope === "" ? "all:" + kind : id ? kind + ":" + id : kind;
        _setRules(cacheRules().filter(r => !((r.library ?? "") === scope && r.key === key)).concat([
            {
                "library": scope,
                "kind": kind,
                "id": id ?? "",
                "limit": limit,
                "key": key,
                "local": scope === "" && !!id,
                "tracks": 0,
                "cached": 0,
                "size": 0
            }
        ]));
        DaemonBridge.request("cache.addRule", params, I18n.tr("Couldn't add it to the cache", "toast when adding an offline rule fails"), null, () => root._refreshCache());
    }

    // the rules as shown until the next cache status replaces them
    function _setRules(rules) {
        cache = Object.assign({}, cache, {
            "rules": rules
        });
    }

    function _refreshCache() {
        _cacheStale = false;
        DaemonBridge.request("cache.status", null, null, s => root.cache = s);
    }

    // changes: {limit} and/or {scope}
    function updateCacheRule(rule, changes) {
        const params = {
            "library": rule.library ?? "",
            "kind": rule.kind
        };
        if (rule.id)
            params.id = rule.id;
        if (changes.limit !== undefined)
            params.limit = changes.limit;
        if (changes.scope !== undefined)
            params.scope = changes.scope;
        const scope = changes.scope ?? rule.library ?? "";
        _setRules((cache.rules ?? []).map(r => (r.library ?? "") === (rule.library ?? "") && r.kind === rule.kind && (r.id ?? "") === (rule.id ?? "") ? Object.assign({}, r, {
                "library": scope,
                "limit": changes.limit ?? r.limit
            }) : r));
        DaemonBridge.request("cache.updateRule", params, I18n.tr("Couldn't save the cache setting", "toast when an offline cache setting is refused"), null, () => root._refreshCache());
    }

    // done() once the status without the rule is in, or the removal failed
    function removeCacheRule(libraryId, kind, id, done) {
        DaemonBridge.request("cache.removeRule", {
            "library": libraryId,
            "kind": kind,
            "id": id ?? ""
        }, I18n.tr("Couldn't remove it from the cache", "toast when removing an offline rule fails"), () => DaemonBridge.request("cache.status", null, null, st => {
                root.cache = st;
                done?.();
            }, () => done?.()), () => done?.());
    }

    function keepTracks(tracks, keep, then) {
        DaemonBridge.request("cache.keep", {
            "tracks": Catalog.refsOf(tracks),
            "keep": keep
        }, keep ? I18n.tr("Couldn't add it to the cache", "toast when adding an offline rule fails") : I18n.tr("Couldn't remove it from the cache", "toast when removing an offline rule fails"), then);
    }

    // hidden while an Undo toast holds the removal back
    function hideRule(libraryId, key, hidden) {
        const next = Object.assign({}, hiddenRules);
        if (hidden)
            next[libraryId + "|" + key] = true;
        else
            delete next[libraryId + "|" + key];
        hiddenRules = next;
    }

    // "Add to cache" of a playlist, album or artist: {shown, kept, blocker}. Ids are "library:id",
    // local playlists ":id".
    function keepState(kind, item) {
        const id = item?.id ?? "";
        const cut = id.indexOf(":");
        if (cut < 0)
            return {
                "shown": false,
                "kept": false,
                "blocker": ""
            };
        const lib = id.substring(0, cut);
        const raw = id.substring(cut + 1);
        const rules = lib === "" ? cacheRules().filter(r => r.local) : rulesFor(lib);
        const kept = rules.some(r => r.kind === kind && r.id === raw);
        if (lib === "")
            return {
                "shown": CatalogService.libraries.some(l => CatalogService.isRemote(l.id)),
                "kept": kept,
                "blocker": ""
            };
        const everything = rules.some(r => r.kind === "everything") && CatalogService.hasCapability(lib, "browse");
        return {
            "shown": CatalogService.isRemote(lib) && (CatalogService.hasCapability(lib, ruleCapability(kind)) || CatalogService.hasCapability(lib, "onlineCatalog")),
            "kept": kept || everything,
            "blocker": everything ? I18n.tr("All of %1 is cached", "why Add to cache is locked on, %1 is the library").arg(CatalogService.libraryName(lib)) : ""
        };
    }

    function setKept(kind, item, keep) {
        const id = item.id;
        const cut = id.indexOf(":");
        const lib = id.substring(0, cut);
        const raw = id.substring(cut + 1);
        if (keep) {
            addCacheRule(lib, kind, raw);
            return;
        }
        _setRules((cache.rules ?? []).filter(r => !((r.library ?? "") === lib && r.kind === kind && r.id === raw)));
        removeCacheRule(lib, kind, raw);
    }

    function setCacheLimit(mb) {
        const limit = Math.max(100, Math.round(mb));
        cache = Object.assign({}, cache, {
            "limit": limit * 1e6
        });
        DaemonBridge.request("cache.setLimit", {
            "mb": limit
        }, I18n.tr("Couldn't save the cache setting", "toast when an offline cache setting is refused"), null, () => root._refreshCache());
    }

    // failed() on an error; done({total, items}); items are {track, size, added, used, played, rules, excluded}, the excluded tracks
    // first when excludedOnly is off, then the copies most recently used first
    function cacheTracks(libraryId, offset, limit, excludedOnly, done, failed) {
        DaemonBridge.request("cache.tracks", {
            "library": libraryId,
            "offset": offset,
            "limit": limit,
            "excluded": excludedOnly
        }, I18n.tr("Couldn't load cached tracks", "toast when the offline cache's track list can't be read"), r => done({
                "total": r.total,
                "items": (r.items ?? []).map(c => Object.assign({}, c, {
                        "track": Catalog.track(c.track)
                    }))
            }), failed);
    }

    function deleteDownload(track, exclude, then, failed) {
        DaemonBridge.request("cache.delete", {
            "track": Catalog.refsOf([track])[0],
            "exclude": exclude
        }, I18n.tr("Couldn't remove the track", "toast when deleting one downloaded track fails"), then, failed);
    }

    function includeDownload(track, then, failed) {
        DaemonBridge.request("cache.include", {
            "track": Catalog.refsOf([track])[0]
        }, I18n.tr("Couldn't cache it again", "toast when lifting a track's exclusion fails"), then, failed);
    }

    function clearCache(libraryId) {
        DaemonBridge.request("cache.clear", libraryId ? {
            "library": libraryId
        } : null, I18n.tr("Couldn't remove the cached tracks", "toast when emptying the offline cache fails"));
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("cache", () => root._onCacheEvent());
        if (DaemonBridge.subscribed)
            _refreshCache();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._refreshCache();
        }
    }
}
