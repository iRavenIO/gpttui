# Projects and Library (measured live 2026-10-12, ChatGPT Go account)

Everything below was seen by clicking through the web app in a separate tab
and recording its requests. A throwaway project "gpttui-probe" was created
and deleted again. Calls go through the page's own `fetch` (the bridge
`api()` helper), like every other gpttui call.

## Sidebar entries

New chat, Scheduled, Library, Plugins, Codex, Explore, Projects (header with
"Add new project" and "Project sidebar options": organize, sort chats by),
Recents. A script `click()` does not press these buttons; a real mouse
press and release does (see composer-tools.md).

## Projects (internal name: gizmo of type "snorlax", id `g-p-...`)

| Action | Request |
|---|---|
| list | `GET /backend-api/gizmos/snorlax/sidebar?conversations_per_gizmo=5&limit=20&owned_only=false` gives `{items:[...],cursor}` |
| pinned | `GET /backend-api/pins?item_type=project` |
| create | `POST /backend-api/projects` `{name, instructions:"", emoji:null, theme:null, memory_scope:"unset"}` gives `{resource:{gizmo:{...}}}` |
| read | `GET /backend-api/gizmos/ID?include_file_limits=true` gives `{gizmo, tools, files, product_features}` |
| edit | `PATCH /backend-api/projects/ID` `{name, instructions, emoji, theme}` (memory_scope presumably the same way) |
| delete | `DELETE /backend-api/gizmos/ID` gives `{deleted:true}`; the UI warns that all its chats and tasks go too, Library files stay |
| its chats | `GET /backend-api/gizmos/ID/conversations?limit=50&owned_only=false` gives `{items,cursor}` |
| its saves | `GET /backend-api/projects/ID/saves?limit=100` |
| connectors | `GET /backend-api/projects/ID/connector_scopes?limit=100` |

The gizmo holds: `id, short_url, instructions, display{name,description,emoji,theme,...}, memory_enabled, memory_scope ("global" or project only), created_at, updated_at, last_interacted_at, current_user_permission{can_delete,...}, is_archived`.

Settings dialog fields: name, icon and colour, instructions (textarea),
memory (Default: shares memory with outside chats; Project-only), Library
access (Enabled while private; sharing the project turns it off), Delete.
The create dialog has name, icon and colour, memory.

### Sources (the project's files)

Upload: `POST /backend-api/files` `{file_name,file_size,mime_type,use_case:"gizmo",gizmo_id,...}`
gives an `upload_url` (PUT the bytes there); then
`POST /backend-api/files/process_upload_stream` `{file_id,file_name,gizmo_id,use_case:"gizmo",entry_surface:"project_sources",index_for_retrieval:true,mime_type}`
(streams progress events); then `POST /backend-api/projects/ID/files` `{files:[{file_id,name,size,type,location:"fs",last_modified}]}`.
Remove: `DELETE /backend-api/projects/ID/files/FILE_ID`.
The "Add sources" dialog offers Upload, Library (pick existing library
files), Paste text (a title and text become `TITLE.txt`) and connected apps
(Google Drive, Slack).

### A chat in a project

Same `POST /backend-api/f/conversation` as any chat, with
`gizmo_id: ID` and `conversation_mode: {kind:"gizmo_interaction", gizmo_id: ID}`.
`POST /backend-api/conversation/init` carries `gizmo_id` too. The page does
this itself when the message is sent from the project page's composer; its
address is `/g/ID/project`, a project chat is `/g/ID-slug/c/CONVERSATION`.
The conversations list returns project chats too (`gizmo_id` is set on them).

## Library (`/library`)

Tabs: Suggested, Favorites, Folders, Images, All. Search box, grid or list
view, filters (file type: Images, Documents, Spreadsheets, Presentations,
PDFs; source: Uploaded, Generated), Upload files, New (Note, Image, Document,
Spreadsheet, Presentation, Folder, Upload files, Connect a plugin).
Item menu: Share, Rename, Download, Add to Favorites, Move to folder, Delete.
Multi-select exists ("Select NAME" boxes).

| Action | Request |
|---|---|
| list and search | `POST /backend-api/files/library` `{cursor,limit:50,categories:[],source:null,include_hidden_files:false,include_saved_entities:true,include_sites:false,trashed_only:false,ranking:"suggested",providers:[...]}` gives `{items:[...],cursor?}` |
| usage | `GET /backend-api/files/library/storage/usage` gives used and allowed bytes (4 GiB on Go) and a breakdown by type and source |
| folders | `GET /backend-api/files/library/directories/path`, `GET /backend-api/files/library/nodes?entry_surface=library&...` |
| favorites | `POST /backend-api/files/library/favorites/status` `{target_refs:[{type:"library_file",library_file_id}]}` |
| sharing | `GET /backend-api/files/library/files/LIBFILE/sharing-state`, `/shares`, `/effective-access` |
| download | `GET /backend-api/files/download/FILE_ID` gives a URL (already used for images) |

A library item: `id (libfile_...), file_id (file_...), file_name, directory_id (libdir_...), mime_type, file_extension, file_size_bytes, library_file_category (text, image, pdf, ...), state, updated_at, record_creation_time, origination_thread_id (the chat it came from), origination_message_id, thumbnail_url, trashed_at`.
Paste-as-file in the composer and every upload land here.

### Library changes (measured on throwaway items, removed again)

| Action | Request |
|---|---|
| upload | `POST /backend-api/files` `{file_name,file_size,mime_type,use_case:"my_files",store_in_library:true,library_persistence_mode:"required",upload_source:"codex_library_upload",entry_surface:"codex_library_upload",...}` gives an `upload_url`; PUT the bytes; `POST /backend-api/files/process_upload_stream` (same fields plus `file_id`, `metadata:{store_in_library:true}`) streams progress |
| browse a folder | `GET /backend-api/files/library/nodes?entry_surface=library&parent_directory_id=DIR&include_files=true&include_saved_entities=true&include_sites=false&include_folder_counts=false&include_onedrive=true&...` gives `{items:[{kind:"file"\|"directory",id,name,parent_directory_id,file_id,mime_type,...}],cursor}`; folders only: `...&include_files=false&include_saved_entities=false`. The root directory id is the `libdir_...` from `directories/path`. |
| new folder | `POST /backend-api/files/library/directories` `{name,parent_directory_id}` gives the directory (its id has no `libdir_` prefix) |
| rename file | `PATCH /backend-api/files/library/files/LIBFILE` `{file_name:"new.txt"}` (the dialog edits the stem, the extension stays) |
| move file | `PATCH /backend-api/files/library/files/LIBFILE/move` `{directory_id}` |
| favorite | `POST /backend-api/files/library/favorites` `{target_ref:{type:"library_file",library_file_id}}` gives `favorite_id`; the removal is the matching DELETE (not measured) |
| delete (to trash) | `POST /backend-api/files/library/files/delete-batch` `{files:[{library_file_id,file_id,parent_directory_id,file_name}]}`; the UI says 30 days in Trash |
| trash list | `POST /backend-api/files/library` with `trashed_only:true` |
| restore | Trash item menu "Restore" (call not measured) |
| delete forever | `DELETE /backend-api/files/library/files/LIBFILE?file_id=...&parent_directory_id=...&file_name=...&soft_...` (the last parameter is cut off in the record: measure again before building) |
| delete folder | `DELETE /backend-api/files/library/directories/DIR` gives `{success:true}`; deletes all files and subfolders for good |
| empty trash | button "Empty file trash": never called |

Folder menu: Share, Rename, Move to folder, Delete folder. File menu in the
trash: Restore, Permanently delete. Library settings: Storage, Trash.

## Not yet measured

Restore from trash, un-favorite, rename and move of a folder, the exact
parameters of delete forever, the share dialogs (library file and project),
the Library picker inside "Add sources", pin and unpin of a project,
archive. Each is measured on a throwaway item right before it is built.

## Library: tabs, filters and search (measured later the same day)

| Screen | Request |
|---|---|
| All (root or a folder) | `GET /backend-api/files/library/nodes?...&parent_directory_id=DIR` as above |
| Images tab | `POST /backend-api/files/library` with `categories:["image"]` |
| Favorites tab | `GET /backend-api/files/library/favorites?limit=50&include_sites=false` gives `{items,cursor}` |
| search and filters | `POST /backend-api/global/search` `{query,query_id:UUID,cursor,limit:20,entrypoint:"library_page",source_requests:[{type:"library",filters:{lanes:["image","document","folder"],library_providers:["native","native_shared"],file_types:["documents"],source:"uploaded",directory_id:null}}]}`; items are `{id:"library:LIBFILE",source_type,source_key:"library:document",title,snippet,update_time}`. `file_types`: documents, images, spreadsheets, presentations, pdfs; `source`: uploaded or generated |
