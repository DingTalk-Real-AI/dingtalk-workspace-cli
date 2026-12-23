#!/usr/bin/env python3
import json,pathlib,tempfile,unittest
from summarize_all_commands import iter_cases

class StreamingMatrixTests(unittest.TestCase):
    def read(self,text):
        with tempfile.TemporaryDirectory() as tmp:
            path=pathlib.Path(tmp)/'matrix.json';path.write_text(text)
            return list(iter_cases(path,chunk_size=1))
    def test_all_rows_and_unicode_survive_chunk_boundaries(self):
        rows=[{'path':'中文','stdout':'[]{}\\n'}, {'path':'tail','pass':True}]
        self.assertEqual(self.read(json.dumps(rows,ensure_ascii=False)),rows)
    def test_truncation_cannot_be_reported_as_complete(self):
        for text in ('[','[{"path":"a"}', '[{"path":"a"},', '[{"path":"a"},{"path":'):
            with self.assertRaises(ValueError):self.read(text)
    def test_invalid_tail_cannot_be_ignored(self):
        for text in ('[{},]','[{}] {}','[{} {}]','{}','[1]'):
            with self.assertRaises(ValueError):self.read(text)
    def test_empty_array_is_valid_json(self):self.assertEqual(self.read(' [] \n'),[])

if __name__=='__main__':unittest.main()
