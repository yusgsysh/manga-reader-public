package exhentai

import "testing"

// myTagsFixture mirrors the real /mytags markup (ids, classes, attribute
// shapes) with dummy credentials, so parse tests run against the same
// structure the live page has.
const myTagsFixture = `<!DOCTYPE html><html><head></head><body>
<script type="text/javascript">
var apiuid = 12345;
var apikey = "deadbeefcafe12345678";
</script>
<form id="tagset_form" action="" method="post">
	<div id="tagset_outer">
		<div><input type="text" name="tagset_name" id="tagset_name" value="Tagset" /></div>
		<div><select onchange="change_tagset(this.value)"><option value="1" selected="selected">Tagset (3)</option></select></div>
		<div><input type="text" name="tagset_color" id="tagcolor" value="" placeholder="#default" size="7" maxlength="7" /></div>
	</div>
</form>
<form id="usertag_form" action="" method="post">
	<input type="hidden" id="usertag_action" name="usertag_action" value="" />
	<div id="usertag_0">
		<div><input type="text" id="tagname_0" name="tagname_new" /></div>
		<div><label class="lc"><input type="checkbox" id="tagwatch_0" name="tagwatch_new" /><span></span> Watched</label></div>
		<div><label class="lc"><input type="checkbox" id="taghide_0" name="taghide_new" /><span></span> Hidden</label></div>
		<div><input type="text" id="tagcolor_0" name="tagcolor_new" class="tagcolor" value="" /></div>
		<div><input type="text" id="tagweight_0" name="tagweight_new" value="10" size="3" maxlength="3" /></div>
	</div>
	<div id="usertag_3437">
		<div><a href="https://exhentai.org/tag/language:chinese"><div id="tagpreview_3437" class="gt" title="language:chinese">chinese</div></a></div>
		<div><label class="lc"><input type="checkbox" id="tagwatch_3437" checked="checked" /><span></span> Watched</label></div>
		<div><label class="lc"><input type="checkbox" id="taghide_3437" /><span></span> Hidden</label></div>
		<div><input type="text" id="tagcolor_3437" class="tagcolor" value="" /></div>
		<div><input type="text" id="tagweight_3437" value="90" size="3" maxlength="3" /></div>
	</div>
	<div id="usertag_304301">
		<div><a href="https://exhentai.org/tag/male:males+only"><div id="tagpreview_304301" class="gt" title="male:males only">m:males only</div></a></div>
		<div><label class="lc"><input type="checkbox" id="tagwatch_304301" /><span></span> Watched</label></div>
		<div><label class="lc"><input type="checkbox" id="taghide_304301" checked="checked" /><span></span> Hidden</label></div>
		<div><input type="text" id="tagcolor_304301" class="tagcolor" value="" /></div>
		<div><input type="text" id="tagweight_304301" value="-10" size="3" maxlength="3" /></div>
	</div>
	<div id="usertag_5354">
		<div><a href="https://exhentai.org/tag/male:gender+change"><div id="tagpreview_5354" class="gt" title="male:gender change">m:gender change</div></a></div>
		<div><label class="lc"><input type="checkbox" id="tagwatch_5354" checked="checked" /><span></span> Watched</label></div>
		<div><label class="lc"><input type="checkbox" id="taghide_5354" /><span></span> Hidden</label></div>
		<div><input type="text" id="tagcolor_5354" class="tagcolor" value="#AABBCC" /></div>
		<div><input type="text" id="tagweight_5354" value="6" size="3" maxlength="3" /></div>
	</div>
</form>
</body></html>`

func TestParseMyTags(t *testing.T) {
	snapshot, err := ParseMyTags([]byte(myTagsFixture))
	if err != nil {
		t.Fatalf("ParseMyTags: %v", err)
	}

	if snapshot.APIUID != 12345 {
		t.Errorf("APIUID = %d, want 12345", snapshot.APIUID)
	}
	if snapshot.APIKey != "deadbeefcafe12345678" {
		t.Errorf("APIKey = %q, want deadbeefcafe12345678", snapshot.APIKey)
	}
	if snapshot.TagsetID != 1 {
		t.Errorf("TagsetID = %d, want 1", snapshot.TagsetID)
	}
	if snapshot.TagsetColor != "" {
		t.Errorf("TagsetColor = %q, want empty", snapshot.TagsetColor)
	}

	if len(snapshot.Tags) != 3 {
		t.Fatalf("tags len = %d, want 3 (usertag_0 is the add row and must be skipped)", len(snapshot.Tags))
	}

	byID := map[int64]UserTag{}
	for _, tag := range snapshot.Tags {
		byID[tag.TagID] = tag
	}

	chinese := byID[3437]
	if chinese.Tag != "language:chinese" || !chinese.Watch || chinese.Hide || chinese.Color != "" || chinese.Weight != 90 {
		t.Errorf("language:chinese = %+v, want watched/90/default colour", chinese)
	}
	males := byID[304301]
	if males.Tag != "male:males only" || males.Watch || !males.Hide || males.Weight != -10 {
		t.Errorf("male:males only = %+v, want hidden/-10", males)
	}
	colored := byID[5354]
	if colored.Tag != "male:gender change" || !colored.Watch || colored.Color != "#AABBCC" || colored.Weight != 6 {
		t.Errorf("male:gender change = %+v, want watched/#AABBCC/6", colored)
	}
}

func TestParseMyTags_MissingCredentials(t *testing.T) {
	_, err := ParseMyTags([]byte(`<html><body><p>login</p></body></html>`))
	if err == nil {
		t.Fatal("expected error for page without apiuid/apikey")
	}
}
