"""Optional isolated UI smoke: python scripts/preset_editor_ui_smoke.py.
Requires playwright and Chromium; no running Go server or campaign is needed.
"""
import os
from pathlib import Path
from urllib.parse import urlsplit
from playwright.sync_api import expect, sync_playwright

WEB = Path(__file__).resolve().parent.parent / "web"
ORIGIN = "http://atlas.test"


def serve_page(route):
    path = urlsplit(route.request.url).path
    if path == "/":
        route.fulfill(content_type="text/html", body="<!doctype html><title>ATLAS smoke</title>")
        return
    module = (WEB / path.lstrip("/")).resolve()
    if module.is_relative_to(WEB) and module.suffix == ".js" and module.is_file():
        route.fulfill(content_type="text/javascript; charset=utf-8", path=module)
    else:
        route.fulfill(status=404)


def main():
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.environ.get("ATLAS_CHROME", "/usr/bin/chromium"), args=["--no-sandbox"])
        page = browser.new_page()
        errors = []
        page.on("pageerror", lambda err: errors.append(str(err)))
        page.route(f"{ORIGIN}/**", serve_page)
        page.goto(f"{ORIGIN}/")
        result = page.evaluate('''async()=>{
            const {PresetEditor}=await import('/rules/preset-editor.js');
            const data={preset:{id:'wolf',name:'Wolf',kind:'monster',stats:{hp:{type:'integer',value:55},alive:{type:'boolean',value:true},note:{type:'string',value:'original'}},actionIds:['bite'],artwork:''},owner:'monsters.toml',registryRevision:7,linked:2,materialized:1,statDefinitions:{hp:{type:'integer',kind:'resource'},alive:{type:'boolean',kind:'resource'},note:{type:'string',kind:'resource'}},actions:{bite:{name:'Bite'}},artwork:{status:'placeholder'}};
            const submissions=[];let uploadCount=0;
            const editor=new PresetEditor({request:async(path,body)=>{if(body){submissions.push(body);return {registryRevision:8};}if(path.includes('media/assets'))return {assets:[{id:'A'}],rulesetMedia:{}};if(path.includes('media/path'))return {path:'media/wolf.png'};return data;},upload:async()=>{uploadCount++;return {asset:{id:'B'},suggestedPath:'media/new.png'};},thumbnail:async()=>new Blob(['x'],{type:'image/png'}),toast:()=>{},onSaved:()=>{}});
            await editor.open('wolf');
            editor.q('[data-name]').value='Wolf new';
            editor.q('[data-stats] input[data-stat-id="hp"]').value='100';
            editor.q('[data-stats] input[data-stat-id="alive"]').checked=false;
            editor.q('[data-stats] input[data-stat-id="note"]').value='';
            await editor.openPicker();
            await editor.selectAsset('A','wolf.png');
            await editor.save();
            const saved=submissions[0];
            await editor.open('wolf');editor.q('[data-name]').value='Canceled';editor.close();
            return {saved,uploadCount,submissions:submissions.length,closed:editor.mount.hidden};
        }''')
        assert result["saved"]["preset"]["stats"] == {"hp": {"type": "integer", "value": 100}, "alive": {"type": "boolean", "value": False}, "note": {"type": "string", "value": ""}}, result
        assert result["saved"]["media"] == {"media/wolf.png": "A"}, result
        assert result["uploadCount"] == 0, result
        assert result["submissions"] == 1 and result["closed"], result

        page.evaluate('''async()=>{
            const {LibraryBrowser}=await import('/library/library-explorer.js');
            const mediaPath='media/old.png',mount=document.createElement('div');
            document.body.append(mount);
            const state={previews:[],applies:0,committed:{[mediaPath]:'A'}};
            const library=new LibraryBrowser(mount,{
                inventoryImport:async()=>({availableFiles:[mediaPath]}),
                previewImport:async(_,options)=>{
                    state.previews.push(options.media);
                    return {availableFiles:[mediaPath],conflictingMedia:[mediaPath]};
                },
                applyImport:async()=>{state.applies++;state.committed[mediaPath]='B';},
            });
            library.setRegistry({registryRevision:7,ruleset:{media:state.committed}});
            window.smokeImport=state;
            library.openImport(new File([], 'ruleset.zip'));
        }''')
        dialog = page.get_by_role("dialog", name="Операция с библиотекой")
        select = dialog.locator(".lb-conflict select")
        apply = dialog.get_by_role("button", name="Применить")
        select.select_option("replace")
        assert apply.is_disabled()
        dialog.get_by_role("button", name="Проверить").click()
        expect(apply).to_be_enabled()
        dialog.get_by_role("button", name="Закрыть").click()
        media = page.evaluate("window.smokeImport")
        assert media == {
            "previews": [{}, {"media/old.png": "replace"}],
            "applies": 0,
            "committed": {"media/old.png": "A"},
        }, media
        assert not errors, errors
        browser.close()
        print("Preset editor and ruleset media import browser smoke: OK")


if __name__ == "__main__":
    main()
