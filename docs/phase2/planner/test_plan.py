import json, unittest
from pathlib import Path
from solve import plan

class TestPlan(unittest.TestCase):
    def setUp(self):
        self.c=json.loads(Path(__file__).with_name('example.json').read_text())
    def test_base(self):
        for integer in [False,True]:
            z=plan(self.c,integer)
            self.assertEqual(z['requests']['interactive'],{'A':200,'B':400})
            self.assertEqual(z['requests']['batch']['A'],400)
            self.assertAlmostEqual(z['expected_cny'],11)
            self.assertTrue(all(v>=-1e-6 for v in z['slack'].values()))
    def test_tight(self):
        self.c['classes']['interactive']['max_breach']=.03
        self.assertEqual(plan(self.c,True)['requests']['interactive']['A'],109)
        self.assertLessEqual(plan(self.c,True)['breach']['interactive'],.03)
    def test_eligible(self):
        self.c['classes']['interactive']['routes']['A']['allowed']=False
        self.assertEqual(plan(self.c)['requests']['interactive'],{'B':600})
    def test_tpm(self):
        self.c['providers']['A']['tpm']=720000
        self.assertEqual(plan(self.c)['requests']['interactive']['A'],0)
    def test_no_plan(self):
        self.c['providers']['B']['rpm']=200
        self.assertEqual(plan(self.c)['state'],'NO_PLAN')
    def test_bad_input(self):
        self.c['classes']['interactive']['routes']['B']['breach']=1.1
        self.assertRaises(ValueError,plan,self.c)
    def test_no_A(self):
        self.c['providers']['A']['rpm']=0
        self.assertEqual(plan(self.c)['expected_cny'],6.40)
    def test_more_supply(self):
        self.c['providers']['A']['rpm']=800
        self.assertEqual(plan(self.c,True)['requests']['interactive']['A'],218)
if __name__=='__main__': unittest.main()
