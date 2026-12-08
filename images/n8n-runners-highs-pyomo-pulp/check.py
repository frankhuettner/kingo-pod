"""One small integer program, solved four ways: each solver in the image
must find the known optimum (plan of step 6, part 6b).

    maximize 5x + 4y  subject to  6x + 4y <= 24,  x + 2y <= 6,  x, y >= 0 integer

The best is x = 4, y = 0, with 20 (the linear relaxation would give 21).
"""

import highspy
import numpy as np
import pulp
import pyomo.environ as pyo
from scipy.optimize import Bounds, LinearConstraint, milp

WANT = 20.0


def check(name, got):
    if abs(got - WANT) > 1e-6:
        raise SystemExit(f"{name}: {got}, want {WANT}")
    print(f"{name}: {got}")


# HiGHS directly
h = highspy.Highs()
h.setOptionValue("output_flag", False)
x = h.addIntegral(lb=0, ub=10)
y = h.addIntegral(lb=0, ub=10)
h.addConstr(6 * x + 4 * y <= 24)
h.addConstr(x + 2 * y <= 6)
h.maximize(5 * x + 4 * y)
check("highspy", h.getInfo().objective_function_value)

# scipy, which uses HiGHS too
res = milp(c=-np.array([5, 4]), constraints=LinearConstraint([[6, 4], [1, 2]], ub=[24, 6]),
           integrality=[1, 1], bounds=Bounds(0, 10))
check("scipy", -res.fun)

# PuLP 4 with HiGHS (its bundled CBC is built for glibc, this image is
# musl); PuLP 4 makes variables through the problem
p = pulp.LpProblem("check", pulp.LpMaximize)
px = p.add_variable("x", lowBound=0, upBound=10, cat="Integer")
py = p.add_variable("y", lowBound=0, upBound=10, cat="Integer")
p += 5 * px + 4 * py
p += 6 * px + 4 * py <= 24
p += px + 2 * py <= 6
p.solve(pulp.HiGHS(msg=False))
check("pulp", pulp.value(p.objective))

# Pyomo with HiGHS
m = pyo.ConcreteModel()
m.x = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))
m.y = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))
m.obj = pyo.Objective(expr=5 * m.x + 4 * m.y, sense=pyo.maximize)
m.a = pyo.Constraint(expr=6 * m.x + 4 * m.y <= 24)
m.b = pyo.Constraint(expr=m.x + 2 * m.y <= 6)
pyo.SolverFactory("appsi_highs").solve(m)
check("pyomo", pyo.value(m.obj))
